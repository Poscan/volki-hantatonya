package routes

import (
	"fmt"
	"testing"

	"github.com/rs/zerolog"

	"surgut-transit/internal/repository/memory"
	"surgut-transit/internal/roadnet"
	"surgut-transit/pkg/geo"
	"surgut-transit/pkg/osm"
)

// GridData — синтетическая сетка двусторонних улиц rows×cols с шагом ~500 м.
func GridData(rows, cols int) *osm.Data {
	data := &osm.Data{Nodes: map[int64]osm.Node{}}
	id := func(r, c int) int64 { return int64(r*1000 + c + 1) }
	for r := range rows {
		for c := range cols {
			data.Nodes[id(r, c)] = osm.Node{ID: id(r, c), Lat: 61.235 + float64(r)*0.0045, Lon: 73.30 + float64(c)*0.0093}
		}
	}
	wayID := int64(1)
	for r := range rows {
		var nodes []int64
		for c := range cols {
			nodes = append(nodes, id(r, c))
		}
		data.Ways = append(data.Ways, osm.Way{ID: wayID, Nodes: nodes, Tags: map[string]string{"highway": "secondary", "name": fmt.Sprintf("улица Широтная %d", r+1)}})
		wayID++
	}
	for c := range cols {
		var nodes []int64
		for r := range rows {
			nodes = append(nodes, id(r, c))
		}
		data.Ways = append(data.Ways, osm.Way{ID: wayID, Nodes: nodes, Tags: map[string]string{"highway": "residential", "name": fmt.Sprintf("улица Меридианная %d", c+1)}})
		wayID++
	}

	return data
}

func TestBuildLoopRoute(t *testing.T) {
	g, err := roadnet.Build(GridData(12, 25), geo.BBox{South: 61, West: 73, North: 62, East: 74})
	if err != nil {
		t.Fatal(err)
	}
	seed := memory.RouteSeed{
		ID: "r1", Number: "1", Color: "#f00", Vehicles: 2,
		Waypoints: [][2]float64{{61.240, 73.31}, {61.250, 73.40}, {61.270, 73.45}, {61.260, 73.33}},
	}
	logger := zerolog.Nop()

	// реальные остановки: по одной у каждого второго перекрёстка широтных улиц,
	// чуть севернее и южнее оси улицы — чтобы были по обе стороны дороги
	var stops []osm.Stop
	for r := range 12 {
		for c := 0; c < 25; c += 2 {
			lat, lon := 61.235+float64(r)*0.0045, 73.30+float64(c)*0.0093+0.004
			stops = append(stops,
				osm.Stop{ID: int64(r*100 + c), Lat: lat - 0.00013, Lon: lon, Name: fmt.Sprintf("Юг %d-%d", r, c), Kind: osm.StopPlatform},
				osm.Stop{ID: int64(10000 + r*100 + c), Lat: lat + 0.00013, Lon: lon, Name: fmt.Sprintf("Север %d-%d", r, c), Kind: osm.StopPlatform},
			)
		}
	}

	route, err := Build(g, seed, stops, DefaultOptions(), &logger)
	if err != nil {
		t.Fatal(err)
	}

	pts := route.Line.Points
	if pts[0] != pts[len(pts)-1] {
		t.Fatalf("route is not a closed loop: %v .. %v", pts[0], pts[len(pts)-1])
	}
	if len(route.SegmentSpeedMS) != len(pts)-1 || len(route.SegmentStreet) != len(pts)-1 {
		t.Fatal("segment attributes do not match path")
	}
	if route.Length() < 5000 {
		t.Fatalf("length = %.0f m, unexpectedly short", route.Length())
	}
	if len(route.Stops) < 3 {
		t.Fatalf("stops = %d", len(route.Stops))
	}
	byName := map[string]bool{}
	for _, st := range stops {
		byName[st.Name] = true
	}
	for i, st := range route.Stops {
		if !byName[st.Name] {
			t.Fatalf("stop %d %q is not from OSM", i, st.Name)
		}
		if i > 0 && st.Distance <= route.Stops[i-1].Distance {
			t.Fatalf("stops are not ordered by distance at %d", i)
		}
	}
	if route.Name == "" {
		t.Fatal("route name must be set")
	}
	t.Logf("route %q: %.1f km, %d stops", route.Name, route.Length()/1000, len(route.Stops))
}

func TestWaypointFarFromRoads(t *testing.T) {
	g, err := roadnet.Build(GridData(3, 3), geo.BBox{South: 61, West: 73, North: 62, East: 74})
	if err != nil {
		t.Fatal(err)
	}
	logger := zerolog.Nop()
	_, err = Build(g, memory.RouteSeed{ID: "x", Waypoints: [][2]float64{{61.24, 73.30}, {62.0, 74.0}}}, nil, DefaultOptions(), &logger)
	if err == nil {
		t.Fatal("expected error for waypoint far from roads")
	}
}
