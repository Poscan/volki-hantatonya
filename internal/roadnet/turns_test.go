package roadnet

import (
	"errors"
	"reflect"
	"testing"

	"surgut-transit/pkg/geo"
	"surgut-transit/pkg/osm"
)

func turnTestRoad(id int64, nodes ...int64) osm.Way {
	return osm.Way{ID: id, Nodes: nodes, Tags: map[string]string{"highway": "primary", "oneway": "yes"}}
}

func turnTestGraph(t *testing.T, ways []osm.Way, restrictions ...osm.TurnRestriction) (*Graph, map[int64]int32) {
	t.Helper()
	data := &osm.Data{
		Nodes: map[int64]osm.Node{
			1: {ID: 1, Lat: 61.250, Lon: 73.390},
			2: {ID: 2, Lat: 61.251, Lon: 73.390},
			3: {ID: 3, Lat: 61.252, Lon: 73.390},
			4: {ID: 4, Lat: 61.251, Lon: 73.394},
			5: {ID: 5, Lat: 61.252, Lon: 73.394},
			6: {ID: 6, Lat: 61.253, Lon: 73.390},
		},
		Ways: ways, TurnRestrictions: restrictions,
	}
	g, err := BuildBus(data, geo.BBox{South: 61, North: 62, West: 73, East: 74})
	if err != nil {
		t.Fatal(err)
	}
	nodes := make(map[int64]int32)
	for i, id := range g.OSMIDs {
		nodes[id] = int32(i)
	}
	return g, nodes
}

func wayIDs(g *Graph, steps []Step) []int64 {
	var result []int64
	for _, step := range steps {
		result = append(result, g.WayIDs[step.Edge.Way])
	}
	return result
}

func TestTurnRestrictionsViaNode(t *testing.T) {
	roads := []osm.Way{
		turnTestRoad(11, 1, 2), turnTestRoad(12, 2, 4),
		turnTestRoad(13, 2, 3), turnTestRoad(14, 3, 4), turnTestRoad(15, 4, 1),
	}
	for _, tc := range []struct {
		name string
		tags map[string]string
		to   int64
		want []int64
	}{
		{"prohibited", map[string]string{"restriction": "no_right_turn"}, 12, []int64{11, 13, 14}},
		{"only", map[string]string{"restriction": "only_straight_on"}, 13, []int64{11, 13, 14}},
		{"PSV exempt", map[string]string{"restriction": "no_right_turn", "except": "bicycle;psv"}, 12, []int64{11, 12}},
		{"bus specific", map[string]string{"restriction:bus": "no_right_turn"}, 12, []int64{11, 13, 14}},
		{"legacy type", map[string]string{"type": "restriction:hgv", "restriction": "no_right_turn"}, 12, []int64{11, 12}},
		{"conditional", map[string]string{"restriction:bus:conditional": "no_right_turn @ (Mo-Fr 08:00-10:00)"}, 12, []int64{11, 13, 14}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, nodes := turnTestGraph(t, roads, osm.TurnRestriction{
				ID: 1, From: []int64{11}, ViaNode: 2, To: []int64{tc.to}, Tags: tc.tags,
			})
			path, err := g.FastestPath(nodes[1], nodes[4], 60/3.6)
			if err != nil {
				t.Fatal(err)
			}
			if got := wayIDs(g, path); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("route = %v, want %v", got, tc.want)
			}
			// Starting at the intersection without an incoming edge does not
			// trigger a restriction for another approach.
			path, err = g.FastestPath(nodes[2], nodes[4], 60/3.6)
			if err != nil || !reflect.DeepEqual(wayIDs(g, path), []int64{12}) {
				t.Fatalf("route from via node = %v, err %v", wayIDs(g, path), err)
			}
		})
	}
}

func TestViaWaysSurviveSelectedStopAndSplitEdge(t *testing.T) {
	roads := []osm.Way{
		turnTestRoad(11, 1, 2), turnTestRoad(12, 2, 3),
		turnTestRoad(13, 3, 6), turnTestRoad(14, 6, 4), turnTestRoad(15, 6, 5),
		turnTestRoad(16, 5, 4), turnTestRoad(17, 4, 1),
	}
	g, nodes := turnTestGraph(t, roads, osm.TurnRestriction{
		ID: 1, From: []int64{11}, ViaWays: []int64{12, 13}, To: []int64{14}, Tags: map[string]string{"restriction": "no_right_turn"},
	})
	step := Step{From: nodes[2], Edge: g.Out[nodes[2]][0]}
	path, choices, err := g.FastestItinerary([][]RoadWaypoint{
		{{Node: nodes[1]}},
		{{Step: step, OnEdge: true, Fraction: .5}},
		{{Node: nodes[3]}},
		{{Node: nodes[4]}},
	}, 60/3.6)
	if err != nil || len(path) != 3 || len(choices) != 4 {
		t.Fatalf("route legs %v, choices %v, err %v", path, choices, err)
	}
	if len(path[0]) != 2 || path[0][1].To != .5 || len(path[1]) != 1 || path[1][0].From != .5 {
		t.Fatalf("stop split incorrect: %v", path)
	}
	var last []Step
	for _, part := range path[2] {
		last = append(last, part.Step)
	}
	if got := wayIDs(g, last); !reflect.DeepEqual(got, []int64{13, 15, 16}) {
		t.Fatalf("forbidden turn after stop: %v", got)
	}

	// The same chain can also require a mandatory turn after the via ways.
	g, nodes = turnTestGraph(t, roads, osm.TurnRestriction{
		ID: 2, From: []int64{11}, ViaWays: []int64{12, 13}, To: []int64{15}, Tags: map[string]string{"restriction": "only_straight_on"},
	})
	all, err := g.FastestPath(nodes[1], nodes[4], 60/3.6)
	if err != nil || !reflect.DeepEqual(wayIDs(g, all), []int64{11, 12, 13, 15, 16}) {
		t.Fatalf("mandatory route = %v, err %v", wayIDs(g, all), err)
	}
}

func TestRestrictionReportsUnreachableWaypoint(t *testing.T) {
	g, nodes := turnTestGraph(t, []osm.Way{turnTestRoad(11, 1, 2), turnTestRoad(12, 2, 1)}, osm.TurnRestriction{
		ID: 1, From: []int64{11}, ViaNode: 2, To: []int64{12}, Tags: map[string]string{"restriction": "no_u_turn"},
	})
	_, _, err := g.FastestItinerary([][]RoadWaypoint{{{Node: nodes[1]}}, {{Node: nodes[2]}}, {{Node: nodes[1]}}}, 60/3.6)
	var unreachable UnreachableWaypointError
	if !errors.As(err, &unreachable) || unreachable.Index != 2 {
		t.Fatalf("expected blocked return waypoint, got %v", err)
	}
}

func TestOnlyTurnOntoClosedRoadDoesNotAllowDifferentExit(t *testing.T) {
	g, nodes := turnTestGraph(t, []osm.Way{
		turnTestRoad(11, 1, 2), turnTestRoad(12, 2, 1),
	}, osm.TurnRestriction{
		ID: 1, From: []int64{11}, ViaNode: 2, To: []int64{13}, Tags: map[string]string{"restriction": "only_right_turn"},
	})
	_, _, err := g.FastestItinerary([][]RoadWaypoint{{{Node: nodes[1]}}, {{Node: nodes[2]}}, {{Node: nodes[1]}}}, 60/3.6)
	if !errors.Is(err, ErrNoPath) {
		t.Fatalf("unavailable mandatory exit must not allow an unrelated turn: %v", err)
	}
}

func TestOnlyTurnViaInaccessibleRoadDoesNotAllowUnrelatedExit(t *testing.T) {
	blocked := turnTestRoad(13, 2, 3)
	blocked.Tags["bus"] = "no"
	g, nodes := turnTestGraph(t, []osm.Way{turnTestRoad(11, 1, 2), turnTestRoad(12, 2, 1), blocked}, osm.TurnRestriction{
		ID: 1, From: []int64{11}, ViaWays: []int64{13}, To: []int64{14}, Tags: map[string]string{"restriction": "only_straight_on"},
	})
	_, _, err := g.FastestItinerary([][]RoadWaypoint{{{Node: nodes[1]}}, {{Node: nodes[2]}}, {{Node: nodes[1]}}}, 60/3.6)
	if !errors.Is(err, ErrNoPath) {
		t.Fatalf("inaccessible via way must not allow an unrelated turn: %v", err)
	}
}
