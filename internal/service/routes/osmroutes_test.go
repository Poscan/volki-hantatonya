package routes

import (
	"testing"

	"github.com/rs/zerolog"

	"surgut-transit/internal/roadnet"
	"surgut-transit/pkg/geo"
	"surgut-transit/pkg/osm"
)

// Маршрут OSM в одну сторону по широтной улице 3 сетки: линии записаны
// вразнобой по направлению, между ними разрыв — кольцо всё равно строится.
func TestBuildFromOSMOneDirection(t *testing.T) {
	g, err := roadnet.Build(GridData(8, 12), geo.BBox{South: 61, West: 73, North: 62, East: 74})
	if err != nil {
		t.Fatal(err)
	}
	lat := 61.235 + 2*0.0045
	lon := func(c float64) float64 { return 73.30 + c*0.0093 }
	rel := osm.Route{
		ID: 42, Ref: "10", From: "Финский", To: "Университет",
		Ways: [][]geo.Point{
			{{Lat: lat, Lon: lon(1)}, {Lat: lat, Lon: lon(3)}},
			// записана задом наперёд
			{{Lat: lat, Lon: lon(6)}, {Lat: lat, Lon: lon(3)}},
			// разрыв: пропущен участок 6..7
			{{Lat: lat, Lon: lon(7)}, {Lat: lat, Lon: lon(10)}},
		},
	}
	const off = 0.00013
	stops := []osm.Stop{
		{ID: 1, Lat: lat - off, Lon: lon(2), Name: "Туда", Kind: osm.StopPlatform},
		{ID: 2, Lat: lat + off, Lon: lon(8), Name: "Обратно", Kind: osm.StopPlatform},
	}
	logger := zerolog.Nop()

	got := BuildFromOSM(g, []osm.Route{rel}, stops, OSMOptions{}, DefaultOptions(), &logger)
	if len(got) != 1 {
		t.Fatalf("routes = %d", len(got))
	}
	r := got[0]
	if r.Number != "10" || r.Name != "Финский — Университет" || r.ID != "osm-42" || r.Vehicles != 3 || r.Color == "" {
		t.Fatalf("route meta: %+v", r)
	}
	pts := r.Line.Points
	if pts[0] != pts[len(pts)-1] {
		t.Fatal("not a closed ring")
	}
	// туда 9 кварталов и обратно по той же улице: ~2×9×~450 м, без петель
	direct := 2 * geo.Distance(geo.Point{Lat: lat, Lon: lon(1)}, geo.Point{Lat: lat, Lon: lon(10)})
	if r.Length() < direct*0.95 || r.Length() > direct*1.1 {
		t.Fatalf("length %.0f m, want about %.0f m", r.Length(), direct)
	}
	for _, p := range pts {
		if absf(p.Lat-lat) > 1e-9 {
			t.Fatalf("ring leaves the OSM street: %+v", p)
		}
	}
	if len(r.Stops) != 2 || r.Stops[0].Name != "Туда" || r.Stops[1].Name != "Обратно" {
		t.Fatalf("stops = %+v", r.Stops)
	}
}

func TestBuildFromOSMRefsFilter(t *testing.T) {
	g, err := roadnet.Build(GridData(4, 6), geo.BBox{South: 61, West: 73, North: 62, East: 74})
	if err != nil {
		t.Fatal(err)
	}
	way := [][]geo.Point{{{Lat: 61.235, Lon: 73.30}, {Lat: 61.235, Lon: 73.33}}}
	rels := []osm.Route{{ID: 1, Ref: "10", Ways: way}, {ID: 2, Ref: "2", Ways: way}, {ID: 3, Ref: "45", Ways: way}}
	logger := zerolog.Nop()

	got := BuildFromOSM(g, rels, nil, OSMOptions{Refs: []string{"45", "2"}, VehiclesPerRoute: 1}, DefaultOptions(), &logger)
	if len(got) != 2 || got[0].Number != "2" || got[1].Number != "45" || got[0].Vehicles != 1 {
		t.Fatalf("got %d routes", len(got))
	}
}

func TestRefLess(t *testing.T) {
	if !refLess("2", "10") || !refLess("10", "10а") || refLess("45", "11") {
		t.Fatal("bad ref order")
	}
}

func TestDropStrays(t *testing.T) {
	p := func(lat, lon float64) geo.Point { return geo.Point{Lat: lat, Lon: lon} }
	ways := [][]geo.Point{
		{p(61.27, 73.41), p(61.27, 73.4101)}, // оторванный кусок в 3 км от остальных
		{p(61.25, 73.36), p(61.25, 73.37)},
		{p(61.25, 73.37), p(61.25, 73.38)},
	}
	if got := dropStrays(ways); len(got) != 2 || got[0][0] != ways[1][0] {
		t.Fatalf("got %v", got)
	}
}
