package traffic

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"surgut-transit/internal/algo/roadnet"
	roadmodel "surgut-transit/internal/model/road"
	routemodel "surgut-transit/internal/model/route"
	"surgut-transit/pkg/geo"
)

type LayerEdge struct {
	ID        roadmodel.EdgeID `json:"id"`
	ProfileID string           `json:"profile_id"`
	Points    [2]geo.Point     `json:"points"`
}

type Layer struct {
	Enabled           bool        `json:"enabled"`
	Influence         float64     `json:"influence"`
	Kind              string      `json:"data_kind"`
	ProfileCount      int         `json:"profile_count"`
	BoundProfileCount int         `json:"bound_profile_count"`
	SlotMinutes       int         `json:"slot_minutes"`
	Profiles          []*Profile  `json:"profiles"`
	Edges             []LayerEdge `json:"edges"`
}

type Network struct {
	layer  Layer
	routes map[string][]*Profile
}

func LoadFiles(cfg Config, graph *roadnet.Graph) (*Catalog, map[roadmodel.EdgeID]*Profile, error) {
	source, err := os.Open(cfg.ProfilesPath)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = source.Close() }()
	catalog, err := LoadProfiles(source)
	if err != nil {
		return nil, nil, err
	}
	if cfg.BindingsPath == "" {
		return catalog, nil, nil
	}
	bindings, err := os.Open(cfg.BindingsPath)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = bindings.Close() }()
	approved, err := LoadBindings(bindings, catalog, graph)
	if err != nil {
		return nil, nil, fmt.Errorf("validate traffic bindings: %w", err)
	}
	return catalog, approved, nil
}

// RoadProfiles resolves the same time profiles for any directed edge in the graph.
type RoadProfiles struct {
	config    Config
	catalog   *Catalog
	approved  map[roadmodel.EdgeID]*Profile
	estimates roadEstimates
}

func NewRoadProfiles(cfg Config, catalog *Catalog, approved map[roadmodel.EdgeID]*Profile) *RoadProfiles {
	source := &RoadProfiles{config: cfg, catalog: catalog, approved: approved}
	if cfg.SyntheticFallback {
		source.estimates = estimateRoads(catalog)
	}
	return source
}

// NewRoadProfilesFromConfig — профили загруженности из файлов конфига
// (profiles_path, bindings_path); без profiles_path — без профилей.
func NewRoadProfilesFromConfig(cfg Config, graph *roadnet.Graph) (*RoadProfiles, error) {
	if cfg.ProfilesPath == "" {
		return NewRoadProfiles(cfg, nil, nil), nil
	}
	catalog, approved, err := LoadFiles(cfg, graph)
	if err != nil {
		return nil, fmt.Errorf("load traffic profiles: %w", err)
	}

	return NewRoadProfiles(cfg, catalog, approved), nil
}

func (r *RoadProfiles) Active() bool {
	return r != nil && r.catalog != nil && r.config.Enabled && r.config.Influence > 0
}

func (r *RoadProfiles) Profile(road roadmodel.RoadEdge) *Profile {
	if r == nil || r.catalog == nil || road.ID.Way == 0 {
		return nil
	}
	if profile := r.approved[road.ID]; profile != nil {
		return profile
	}
	return r.estimates.profile(road.Highway, road.Name)
}

func (r *RoadProfiles) newLayer() Layer {
	layer := Layer{Enabled: r.Active(), Influence: r.config.Influence, SlotMinutes: SlotMinutes, Profiles: []*Profile{}, Edges: []LayerEdge{}}
	if r.catalog == nil {
		return layer
	}
	layer.Kind, layer.ProfileCount = r.catalog.Kind, len(r.catalog.Profiles)
	bound := map[string]bool{}
	for _, profile := range r.approved {
		bound[profile.ID] = true
	}
	layer.BoundProfileCount = len(bound)
	return layer
}

func (layer *Layer) includeProfiles(profiles map[string]*Profile) {
	for _, p := range profiles {
		layer.Profiles = append(layer.Profiles, p)
	}
	slices.SortFunc(layer.Profiles, func(a, b *Profile) int { return strings.Compare(a.ID, b.ID) })
}

// GraphLayer includes eligible roads even when they aren't in a scheduled bus route.
func (r *RoadProfiles) GraphLayer(graph *roadnet.Graph) Layer {
	layer := r.newLayer()
	if !layer.Enabled {
		return layer
	}
	profiles := map[string]*Profile{}
	type segment struct {
		way, from, to int64
		profile       string
	}
	seen := map[segment]bool{}
	for from, outgoing := range graph.Out {
		for _, edge := range outgoing {
			road := graph.RoadEdge(roadnet.Step{From: int32(from), Edge: edge})
			if profile := r.Profile(road); profile != nil {
				key := segment{road.ID.Way, min(road.ID.From, road.ID.To), max(road.ID.From, road.ID.To), profile.ID}
				if seen[key] {
					continue
				}
				seen[key] = true
				profiles[profile.ID] = profile
				layer.Edges = append(layer.Edges, LayerEdge{
					ID: road.ID, ProfileID: profile.ID, Points: [2]geo.Point{graph.Points[from], graph.Points[edge.To]},
				})
			}
		}
	}
	layer.includeProfiles(profiles)
	return layer
}

// TravelSeconds integrates free-flow work in small virtual time steps so a long
// edge can pick up a changing profile before the bus leaves it.
func (r *RoadProfiles) TravelSeconds(profile *Profile, start time.Time, freeFlow float64) float64 {
	if !r.Active() || profile == nil || freeFlow <= 0 {
		return freeFlow
	}
	const step = 15.0
	var elapsed float64
	for freeFlow > 0 {
		at := start.Add(time.Duration(elapsed * float64(time.Second)))
		factor := EffectiveFactor(At(at).Interpolate(profile).Factor, r.config.Influence)
		span := freeFlow / factor
		if span <= step {
			return elapsed + span
		}
		elapsed += step
		freeFlow -= step * factor
	}
	return elapsed
}

func NewNetwork(cfg Config, catalog *Catalog, approved map[roadmodel.EdgeID]*Profile, routes []*routemodel.Route) *Network {
	source := NewRoadProfiles(cfg, catalog, approved)
	n := &Network{layer: source.newLayer(), routes: make(map[string][]*Profile)}
	if catalog == nil {
		return n
	}
	profiles := map[string]*Profile{}
	seen := map[roadmodel.EdgeID]bool{}
	for _, route := range routes {
		var refs []*Profile
		for i, road := range route.SegmentRoads {
			profile := source.Profile(road)
			if profile == nil {
				continue
			}
			if refs == nil {
				refs = make([]*Profile, len(route.SegmentRoads))
			}
			refs[i] = profile
			profiles[profile.ID] = profile
			if !seen[road.ID] {
				seen[road.ID] = true
				n.layer.Edges = append(n.layer.Edges, LayerEdge{
					ID: road.ID, ProfileID: profile.ID, Points: [2]geo.Point{route.Line.Points[i], route.Line.Points[i+1]},
				})
			}
		}
		if refs != nil {
			n.routes[route.ID] = refs
		}
	}
	n.layer.includeProfiles(profiles)
	return n
}

func (n *Network) Layer() Layer { return n.layer }

func (n *Network) Active() bool { return n != nil && n.layer.Enabled && n.layer.Influence > 0 }

func (n *Network) AffectsRoute(routeID string) bool {
	return n.Active() && n.routes[routeID] != nil
}

func (n *Network) Factor(routeID string, segment int, at time.Time) float64 {
	if !n.Active() {
		return 1
	}
	profiles := n.routes[routeID]
	if segment < 0 || segment >= len(profiles) || profiles[segment] == nil {
		return 1
	}
	return EffectiveFactor(At(at).Interpolate(profiles[segment]).Factor, n.layer.Influence)
}
