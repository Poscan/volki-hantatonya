package roadnet

import (
	"math"
	"testing"

	"surgut-transit/pkg/geo"
	"surgut-transit/pkg/osm"
)

// line: 1 — 2 — 3 по долготе, 3 → 4 односторонняя тупиковая ветка.
func testData() *osm.Data {
	return &osm.Data{
		Nodes: map[int64]osm.Node{
			1: {ID: 1, Lat: 61.25, Lon: 73.30},
			2: {ID: 2, Lat: 61.25, Lon: 73.31},
			3: {ID: 3, Lat: 61.25, Lon: 73.32},
			4: {ID: 4, Lat: 61.26, Lon: 73.32},
		},
		Ways: []osm.Way{
			{ID: 10, Nodes: []int64{1, 2, 3}, Tags: map[string]string{"highway": "primary", "name": "проспект Ленина"}},
			{ID: 11, Nodes: []int64{3, 4}, Tags: map[string]string{"highway": "residential", "oneway": "yes"}},
			{ID: 12, Nodes: []int64{1, 4}, Tags: map[string]string{"highway": "footway"}},
		},
	}
}

func TestBuildKeepsStronglyConnectedPart(t *testing.T) {
	g, err := Build(testData(), geo.BBox{South: 61, West: 73, North: 62, East: 74})
	if err != nil {
		t.Fatal(err)
	}
	// узел 4 достижим только в одну сторону, footway не учитывается
	if g.Nodes() != 3 {
		t.Fatalf("nodes = %d, want 3", g.Nodes())
	}
	if g.Edges() != 4 {
		t.Fatalf("edges = %d, want 4 (two-way 1-2-3)", g.Edges())
	}
}

func TestShortestPath(t *testing.T) {
	g, err := Build(testData(), geo.BBox{South: 61, West: 73, North: 62, East: 74})
	if err != nil {
		t.Fatal(err)
	}
	from, _ := g.Nearest(geo.Point{Lat: 61.25, Lon: 73.30})
	to, _ := g.Nearest(geo.Point{Lat: 61.25, Lon: 73.32})

	steps, err := g.ShortestPath(from, to)
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 2 {
		t.Fatalf("steps = %d, want 2", len(steps))
	}
	if g.WayNames[steps[0].Edge.Way] != "проспект Ленина" {
		t.Fatalf("street = %q", g.WayNames[steps[0].Edge.Way])
	}
	if s := steps[0].Edge.SpeedMS * 3.6; s < 54 || s > 56 {
		t.Fatalf("primary speed = %.1f km/h, want 55", s)
	}
}

func TestBuildExcludesShortcutsClosedToBuses(t *testing.T) {
	for _, tc := range []struct {
		tags map[string]string
		want int
	}{
		{map[string]string{"highway": "footway"}, 2},
		{map[string]string{"highway": "motorway", "area": "yes"}, 2},
		{map[string]string{"highway": "motorway", "motor_vehicle": "no"}, 2},
		{map[string]string{"highway": "motorway", "bus": "no", "motor_vehicle": "yes"}, 2},
		{map[string]string{"highway": "motorway", "bus": "designated", "motor_vehicle": "no"}, 1},
	} {
		data := testData()
		data.Ways = append(data.Ways, osm.Way{ID: 13, Nodes: []int64{1, 3}, Tags: tc.tags})
		g, err := Build(data, geo.BBox{})
		if err != nil {
			t.Fatal(err)
		}
		from, _ := g.Nearest(geo.Point{Lat: 61.25, Lon: 73.30})
		to, _ := g.Nearest(geo.Point{Lat: 61.25, Lon: 73.32})
		steps, err := g.ShortestPath(from, to)
		if err != nil || len(steps) != tc.want {
			t.Errorf("shortcut %+v: %d steps, want %d; err=%v", tc.tags, len(steps), tc.want, err)
		}
	}
}

func TestOneway(t *testing.T) {
	data := &osm.Data{
		Nodes: map[int64]osm.Node{
			1: {ID: 1, Lat: 61.25, Lon: 73.30},
			2: {ID: 2, Lat: 61.25, Lon: 73.31},
			3: {ID: 3, Lat: 61.26, Lon: 73.31},
		},
		Ways: []osm.Way{
			// кольцо 1 → 2 → 3 → 1 только в одну сторону
			{ID: 1, Nodes: []int64{1, 2, 3, 1}, Tags: map[string]string{"highway": "secondary", "junction": "roundabout"}},
		},
	}
	g, err := Build(data, geo.BBox{South: 61, West: 73, North: 62, East: 74})
	if err != nil {
		t.Fatal(err)
	}
	a, _ := g.Nearest(geo.Point{Lat: 61.25, Lon: 73.31})
	b, _ := g.Nearest(geo.Point{Lat: 61.25, Lon: 73.30})
	// из 2 в 1 напрямую нельзя: только через 3
	steps, err := g.ShortestPath(a, b)
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 2 {
		t.Fatalf("steps = %d, want 2 (via node 3)", len(steps))
	}
}

func TestNoRoads(t *testing.T) {
	data := &osm.Data{Nodes: map[int64]osm.Node{1: {ID: 1}}, Ways: []osm.Way{{ID: 1, Nodes: []int64{1}, Tags: map[string]string{"highway": "footway"}}}}
	if _, err := Build(data, geo.BBox{}); err == nil {
		t.Fatal("expected error")
	}
}

func TestParseMaxSpeed(t *testing.T) {
	cases := map[string]float64{"": 0, "60": 60, "30 mph": 30 * 1.609, "RU:urban": 60, "none": 0}
	for in, want := range cases {
		if got := parseMaxSpeed(in); math.Abs(got-want) > 1e-9 {
			t.Errorf("parseMaxSpeed(%q) = %v, want %v", in, got, want)
		}
	}
}
