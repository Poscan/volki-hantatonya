package roadnet

import (
	"testing"

	"surgut-transit/pkg/geo"
	"surgut-transit/pkg/osm"
)

func TestBusGraphUsesDirectedOSMPermissions(t *testing.T) {
	for _, tc := range []struct {
		name              string
		tags              map[string]string
		forward, backward bool
	}{
		{"ordinary public road", map[string]string{"highway": "primary"}, true, true},
		{"path is not a road class", map[string]string{"highway": "footway", "bus": "yes"}, false, false},
		{"area is not a directed road", map[string]string{"highway": "primary", "area": "yes"}, false, false},
		{"private road", map[string]string{"highway": "primary", "access": "private"}, false, false},
		{"restricted through access", map[string]string{"highway": "living_street", "motor_vehicle": "destination"}, false, false},
		{"specific permission overrides private road", map[string]string{"highway": "primary", "access": "private", "psv": "designated"}, true, true},
		{"bus ban overrides public service permission", map[string]string{"highway": "primary", "bus": "no", "psv": "yes"}, false, false},
		{"bus permission overrides generic directional restriction", map[string]string{"highway": "primary", "bus": "yes", "access:backward": "no"}, true, true},
		{"blocked lanes in one direction", map[string]string{"highway": "primary", "bus:lanes:forward": "no|no"}, false, true},
		{"one bus lane remains", map[string]string{"highway": "primary", "bus:lanes:forward": "no|designated", "access:lanes:forward": "no|no"}, true, true},
		{"no usable lane inherits PSV restriction", map[string]string{"highway": "primary", "bus:lanes:forward": "|no", "psv:lanes:forward": "private|yes"}, false, true},
		{"oneway lane access", map[string]string{"highway": "primary", "oneway": "yes", "bus:lanes": "no|no"}, false, false},
		{"direction-specific bus ban", map[string]string{"highway": "primary", "bus": "yes", "bus:backward": "no"}, true, false},
		{"direction-specific bus approval", map[string]string{"highway": "primary", "access": "no", "bus:backward": "yes"}, false, true},
		{"busway available by class", map[string]string{"highway": "busway", "access": "no"}, true, true},
		{"explicit busway bus ban", map[string]string{"highway": "busway", "bus": "no"}, false, false},
		{"service needs explicit transit permission", map[string]string{"highway": "service", "access": "yes"}, false, false},
		{"pedestrian street needs explicit transit permission", map[string]string{"highway": "pedestrian", "motor_vehicle": "yes"}, false, false},
		{"buses permitted on pedestrian street", map[string]string{"highway": "pedestrian", "bus": "yes"}, true, true},
		{"track without public bus permission", map[string]string{"highway": "track"}, false, false},
		{"service permits buses in one direction", map[string]string{"highway": "service", "psv:forward": "yes", "access": "no"}, true, false},
		{"oneway access", map[string]string{"highway": "secondary", "oneway": "yes"}, true, false},
		{"reverse oneway", map[string]string{"highway": "secondary", "oneway": "-1"}, false, true},
		{"bus contraflow", map[string]string{"highway": "secondary", "oneway": "yes", "oneway:bus": "no"}, true, true},
		{"psv contraflow", map[string]string{"highway": "secondary", "oneway": "yes", "oneway:psv": "no"}, true, true},
		{"bus rule overrides PSV", map[string]string{"highway": "secondary", "oneway": "yes", "oneway:psv": "no", "oneway:bus": "-1"}, false, true},
		{"legacy contraflow", map[string]string{"highway": "secondary", "oneway": "yes", "busway:right": "opposite_lane"}, true, true},
		{"conditional one-way road conservatively allows only forward", map[string]string{"highway": "secondary", "oneway:conditional": "yes @ (Mo-Fr 07:00-19:00)"}, true, false},
		{"alternating road requires a dynamic direction", map[string]string{"highway": "secondary", "oneway": "alternating"}, false, false},
		{"known conditional bus ban is conservative", map[string]string{"highway": "primary", "bus:backward:conditional": "no @ (Mo-Fr 07:00-19:00)"}, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := testData()
			data.Ways = append(data.Ways, osm.Way{ID: 42, Nodes: []int64{1, 3}, Tags: tc.tags})
			graph, err := BuildBus(data, geo.BBox{})
			if err != nil {
				t.Fatal(err)
			}
			hasEdge := func(from, to int64) bool {
				for i, edges := range graph.Out {
					for _, edge := range edges {
						id := graph.RoadEdge(Step{From: int32(i), Edge: edge}).ID
						if id.Way == 42 && id.From == from && id.To == to {
							return true
						}
					}
				}
				return false
			}
			if forward, backward := hasEdge(1, 3), hasEdge(3, 1); forward != tc.forward || backward != tc.backward {
				t.Errorf("directions (%t, %t), want (%t, %t); tags %v", forward, backward, tc.forward, tc.backward, tc.tags)
			}
		})
	}
}
