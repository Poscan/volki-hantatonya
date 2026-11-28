package roadnet

import (
	"errors"
	"testing"

	"surgut-transit/pkg/geo"
)

const (
	testSpeedMS  = 15
	testGridStep = 0.001
)

func squareGraph() *Graph {
	points := []geo.Point{
		{Lat: 61, Lon: 73},
		{Lat: 61, Lon: 73 + testGridStep},
		{Lat: 61, Lon: 73 + 2*testGridStep},
		{Lat: 61 + testGridStep, Lon: 73},
		{Lat: 61 + testGridStep, Lon: 73 + 2*testGridStep},
	}
	roads := [][2]int32{{0, 1}, {1, 2}, {0, 3}, {3, 4}, {4, 2}}
	g := &Graph{Points: points, Out: make([][]Edge, len(points))}
	for way, road := range roads {
		a, b := road[0], road[1]
		length := geo.Distance(points[a], points[b])
		edge := Edge{Length: length, Cost: length, SpeedMS: testSpeedMS, Way: int32(way)}
		forward, backward := edge, edge
		forward.To, forward.Forward = b, true
		backward.To = a
		g.Out[a] = append(g.Out[a], forward)
		g.Out[b] = append(g.Out[b], backward)
	}
	return g
}

func stepBetween(g *Graph, from, to int32) Step {
	for _, edge := range g.Out[from] {
		if edge.To == to {
			return Step{From: from, Edge: edge}
		}
	}
	panic("no edge")
}

func visitedNodes(parts []RoadPart) []int32 {
	nodes := make([]int32, 0, len(parts)+1)
	nodes = append(nodes, parts[0].Step.From)
	for _, part := range parts {
		nodes = append(nodes, part.Step.Edge.To)
	}
	return nodes
}

func TestFastestItineraryAvoidingGoesAroundClosedRoad(t *testing.T) {
	g := squareGraph()
	waypoints := [][]RoadWaypoint{{{Node: 0}}, {{Node: 2}}}

	open, _, err := g.FastestItinerary(waypoints, testSpeedMS)
	if err != nil {
		t.Fatal(err)
	}
	if got := visitedNodes(open[0]); len(got) != 3 || got[1] != 1 {
		t.Fatalf("open road: got path %v, want 0-1-2", got)
	}

	closed := ClosedRoads{}
	closed.Add(g.BothDirections(stepBetween(g, 0, 1)))
	detour, _, err := g.FastestItineraryAvoiding(waypoints, testSpeedMS, closed)
	if err != nil {
		t.Fatal(err)
	}
	want := []int32{0, 3, 4, 2}
	got := visitedNodes(detour[0])
	if len(got) != len(want) {
		t.Fatalf("closed road: got path %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("closed road: got path %v, want %v", got, want)
		}
	}
}

func TestFastestItineraryAvoidingReportsStopOnClosedRoad(t *testing.T) {
	g := squareGraph()
	closedStep := stepBetween(g, 0, 1)
	closed := ClosedRoads{}
	closed.Add(g.BothDirections(closedStep))
	waypoints := [][]RoadWaypoint{
		{{Node: 3}},
		{{Step: closedStep, Fraction: .5, OnEdge: true}},
		{{Node: 2}},
	}

	_, _, err := g.FastestItineraryAvoiding(waypoints, testSpeedMS, closed)
	var unreachable UnreachableWaypointError
	if !errors.As(err, &unreachable) || unreachable.Index != 1 {
		t.Fatalf("got %v, want waypoint 1 unreachable", err)
	}
}

func TestFastestItineraryAvoidingKeepsSharedGraph(t *testing.T) {
	g := squareGraph()
	closed := ClosedRoads{}
	closed.Add(g.BothDirections(stepBetween(g, 0, 1)))
	waypoints := [][]RoadWaypoint{{{Node: 0}}, {{Node: 2}}}
	if _, _, err := g.FastestItineraryAvoiding(waypoints, testSpeedMS, closed); err != nil {
		t.Fatal(err)
	}

	open, _, err := g.FastestItinerary(waypoints, testSpeedMS)
	if err != nil {
		t.Fatal(err)
	}
	if got := visitedNodes(open[0]); len(got) != 3 {
		t.Fatalf("got path %v after closed search, want 0-1-2", got)
	}
}

func TestNearestRoadAndBothDirections(t *testing.T) {
	g := squareGraph()
	point := geo.Point{Lat: 61 + testGridStep/10, Lon: 73 + testGridStep/2}

	road, offset := g.NearestRoad(point)
	if offset > 20 {
		t.Fatalf("offset %.1f m, want close to the road", offset)
	}
	ends := [2]int32{road.Step.From, road.Step.Edge.To}
	if ends != [2]int32{0, 1} && ends != [2]int32{1, 0} {
		t.Fatalf("got road %v, want segment 0-1", ends)
	}
	if steps := g.BothDirections(road.Step); len(steps) != 2 {
		t.Fatalf("got %d directions, want 2", len(steps))
	}
}
