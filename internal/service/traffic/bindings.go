package traffic

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode"

	"surgut-transit/internal/algo/roadnet"
	roadmodel "surgut-transit/internal/model/road"
)

type Binding struct {
	ProfileID string           `json:"profile_id"`
	Edge      roadmodel.EdgeID `json:"edge"`
}

func LoadBindings(reader io.Reader, catalog *Catalog, graph *roadnet.Graph) (map[roadmodel.EdgeID]*Profile, error) {
	var file struct {
		Bindings []Binding `json:"bindings"`
	}
	if err := json.NewDecoder(reader).Decode(&file); err != nil {
		return nil, err
	}
	if file.Bindings == nil {
		return nil, fmt.Errorf("traffic bindings file must contain a bindings array")
	}
	approved := make(map[roadmodel.EdgeID]*Profile, len(file.Bindings))
	if len(file.Bindings) == 0 {
		return approved, nil
	}
	edges := make(map[roadmodel.EdgeID]bool)
	for from, outgoing := range graph.Out {
		for _, edge := range outgoing {
			id := graph.RoadEdge(roadnet.Step{From: int32(from), Edge: edge}).ID
			edges[id] = true
		}
	}
	for _, binding := range file.Bindings {
		profile := catalog.Profiles[binding.ProfileID]
		if profile == nil || !edges[binding.Edge] || approved[binding.Edge] != nil {
			return nil, fmt.Errorf("invalid, stale or conflicting binding for %q at %+v", binding.ProfileID, binding.Edge)
		}
		approved[binding.Edge] = profile
	}
	return approved, nil
}

type Candidate struct {
	ProfileID string             `json:"profile_id"`
	Label     string             `json:"label"`
	Reason    string             `json:"reason"`
	Ways      []int64            `json:"candidate_way_ids,omitempty"`
	Adjacent  []roadmodel.EdgeID `json:"junction_edge_candidates,omitempty"`
}

func roadKey(value string) string {
	value = strings.ReplaceAll(strings.ToLower(value), "ё", "е")
	words := strings.FieldsFunc(value, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' })
	words = slices.DeleteFunc(words, func(word string) bool {
		switch word {
		case "улица", "ул", "проспект", "пр-т", "тракт", "шоссе", "ш", "пр-та":
			return true
		}
		return false
	})
	return strings.Join(words, " ")
}

func streetMatches(name, key string) bool {
	name, key = roadKey(name), roadKey(key)
	if key == "" {
		return false
	}
	return name == key || key == "нефтеюганского" && name == "нефтеюганское" ||
		key == "а мира" && name == "мира" || key == "комсомольского а" && name == "комсомольский" ||
		key == "югорского а" && name == "югорский"
}

// Candidates reports possible locations for manual review. It never creates bindings.
func Candidates(catalog *Catalog, graph *roadnet.Graph, approved map[roadmodel.EdgeID]*Profile) []Candidate {
	bound := map[string]bool{}
	for _, profile := range approved {
		bound[profile.ID] = true
	}
	keys := make([]string, 0, len(catalog.Profiles))
	for id := range catalog.Profiles {
		keys = append(keys, id)
	}
	slices.Sort(keys)
	result := make([]Candidate, 0, len(keys))
	for _, id := range keys {
		if bound[id] {
			continue
		}
		p := catalog.Profiles[id]
		result = append(result, candidatesFor(p, graph))
	}
	return result
}

func candidatesFor(p *Profile, graph *roadnet.Graph) Candidate {
	c := Candidate{ProfileID: p.ID, Label: p.Label}
	names := make([]bool, len(graph.WayNames))
	cross := make([]bool, len(graph.WayNames))
	for i, name := range graph.WayNames {
		names[i], cross[i] = streetMatches(name, p.Road), streetMatches(name, p.Cross)
	}
	junction := make([]bool, len(graph.Out))
	for from, outgoing := range graph.Out {
		for _, edge := range outgoing {
			if cross[edge.Way] {
				junction[from], junction[edge.To] = true, true
			}
		}
	}
	ways := map[int64]bool{}
	for from, outgoing := range graph.Out {
		for _, edge := range outgoing {
			if !names[edge.Way] {
				continue
			}
			id := graph.RoadEdge(roadnet.Step{From: int32(from), Edge: edge}).ID
			ways[id.Way] = true
			if junction[from] || junction[edge.To] {
				c.Adjacent = append(c.Adjacent, id)
			}
		}
	}
	for id := range ways {
		c.Ways = append(c.Ways, id)
	}
	slices.Sort(c.Ways)
	slices.SortFunc(c.Adjacent, compareEdge)
	c.Adjacent = slices.Compact(c.Adjacent)
	switch {
	case len(c.Ways) == 0:
		c.Reason = "street_not_found"
	case p.Cross == "":
		c.Reason = "unknown_segment_and_direction"
	case len(c.Adjacent) == 0:
		c.Reason = "no_shared_osm_junction"
	default:
		c.Reason = "junction_found_extent_and_direction_unknown"
	}
	return c
}

func compareEdge(a, b roadmodel.EdgeID) int {
	if a.Way < b.Way {
		return -1
	}
	if a.Way > b.Way {
		return 1
	}
	if a.From < b.From {
		return -1
	}
	if a.From > b.From {
		return 1
	}
	if a.To < b.To {
		return -1
	}
	if a.To > b.To {
		return 1
	}
	return 0
}
