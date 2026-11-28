package traffic

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"surgut-transit/internal/model"
	"surgut-transit/internal/roadnet"
	"surgut-transit/pkg/geo"
)

type LayerEdge struct {
	ID        model.EdgeID `json:"id"`
	ProfileID string       `json:"profile_id"`
	Points    [2]geo.Point `json:"points"`
}

type Layer struct {
	Enabled           bool        `json:"enabled"`
	Influence         float64     `json:"influence"`
	Kind              string      `json:"data_kind"`
	ProfileCount      int         `json:"profile_count"`
	BoundProfileCount int         `json:"bound_profile_count"`
	Profiles          []*Profile  `json:"profiles"`
	Edges             []LayerEdge `json:"edges"`
}

type Network struct {
	layer  Layer
	routes map[string][]*Profile
}

func LoadFiles(cfg Config, graph *roadnet.Graph) (*Catalog, map[model.EdgeID]*Profile, error) {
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

func NewNetwork(cfg Config, catalog *Catalog, approved map[model.EdgeID]*Profile, routes []*model.Route) *Network {
	layer := Layer{Enabled: cfg.Enabled, Influence: cfg.Influence, Profiles: []*Profile{}, Edges: []LayerEdge{}}
	n := &Network{layer: layer, routes: make(map[string][]*Profile)}
	if catalog == nil {
		return n
	}
	n.layer.Kind, n.layer.ProfileCount = catalog.Kind, len(catalog.Profiles)
	bound := map[string]bool{}
	for _, profile := range approved {
		bound[profile.ID] = true
	}
	n.layer.BoundProfileCount = len(bound)
	profiles := map[string]*Profile{}
	seen := map[model.EdgeID]bool{}
	for _, route := range routes {
		if len(route.SegmentRoads) == 0 {
			continue
		}
		var refs []*Profile
		for i, road := range route.SegmentRoads {
			if road.ID.Way == 0 {
				continue
			}
			profile := approved[road.ID]
			if profile == nil && cfg.SyntheticFallback && arterial(road.Highway) {
				profile = catalog.Fallback
			}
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
	for _, p := range profiles {
		n.layer.Profiles = append(n.layer.Profiles, p)
	}
	slices.SortFunc(n.layer.Profiles, func(a, b *Profile) int { return strings.Compare(a.ID, b.ID) })
	return n
}

func arterial(highway string) bool {
	switch strings.TrimSuffix(highway, "_link") {
	case "motorway", "trunk", "primary", "secondary":
		return true
	}
	return false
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
