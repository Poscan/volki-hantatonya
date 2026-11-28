package routes

import (
	"testing"

	"surgut-transit/internal/model"
	"surgut-transit/pkg/geo"
	"surgut-transit/pkg/osm"
)

// Кольцо туда-обратно по одной двусторонней улице: на восток, затем на запад.
func backAndForth() *model.Route {
	a, b := geo.Point{Lat: 61.25, Lon: 73.30}, geo.Point{Lat: 61.25, Lon: 73.32}
	line := geo.NewPolyline([]geo.Point{a, b, a})

	return &model.Route{ID: "r", Line: line, SegmentStreet: []string{"улица Тестовая", "улица Тестовая"}}
}

func TestMatchStopsRespectsSide(t *testing.T) {
	r := backAndForth()
	const off = 0.000135 // ~15 м по широте
	stops := []osm.Stop{
		// южнее оси: справа по ходу на восток
		{ID: 1, Lat: 61.25 - off, Lon: 73.305, Name: "Школа", Kind: osm.StopPlatform},
		// stop_position той же остановки на дороге — сливается с платформой
		{ID: 2, Lat: 61.25, Lon: 73.3051, Name: "Школа", Kind: osm.StopPosition},
		// севернее оси: справа по ходу на запад
		{ID: 3, Lat: 61.25 + off, Lon: 73.315, Name: "Больница", Kind: osm.StopPlatform},
		// далеко от дороги — не на маршруте
		{ID: 4, Lat: 61.251, Lon: 73.31, Name: "Двор", Kind: osm.StopPlatform},
	}

	got := matchStops(r, stops, DefaultOptions())

	// на восток: Школа (stop_position на оси попадает и в обратный проход), на запад: Больница
	names := []string{}
	for _, s := range got {
		names = append(names, s.Name)
	}
	if len(got) < 2 || got[0].Name != "Школа" || got[0].ID != "r-osm1" {
		t.Fatalf("stops = %v", names)
	}
	var westbound []string
	half := r.Length() / 2
	for _, s := range got {
		if s.Distance > half {
			westbound = append(westbound, s.Name)
		}
		if s.Name == "Двор" {
			t.Fatalf("far stop matched: %v", names)
		}
		if s.Name == "Больница" && s.Distance < half {
			t.Fatalf("Больница matched on the eastbound pass (wrong side): %v", names)
		}
	}
	if len(westbound) == 0 || westbound[0] != "Больница" {
		t.Fatalf("westbound stops = %v", westbound)
	}
	if got[0].Position.Lat != stops[0].Lat {
		t.Fatal("stop position must be the real OSM position")
	}
}

func TestMergeCloseAcrossLoopSeam(t *testing.T) {
	cs := []candidate{
		{stop: osm.Stop{ID: 1, Name: "A", Kind: osm.StopPosition}, distance: 10},
		{stop: osm.Stop{ID: 2, Name: "B", Kind: osm.StopPlatform}, distance: 500},
		{stop: osm.Stop{ID: 3, Name: "A", Kind: osm.StopPlatform}, distance: 990},
	}
	got := mergeClose(cs, 1000, 120)
	if len(got) != 2 || got[0].stop.ID != 3 || got[1].stop.ID != 2 {
		t.Fatalf("merged = %+v", got)
	}
}

func TestMergeSameName(t *testing.T) {
	cs := []candidate{
		{stop: osm.Stop{ID: 1, Name: "Агенство воздушных сообщений", Kind: osm.StopPlatform}, distance: 100, offset: 20},
		{stop: osm.Stop{ID: 2, Name: "Агентство воздушных сообщений", Kind: osm.StopPlatform}, distance: 250, offset: 10},
		{stop: osm.Stop{ID: 3, Name: "улица Бахилова", Kind: osm.StopPlatform}, distance: 400},
		{stop: osm.Stop{ID: 4, Name: "улица Бахилова", Kind: osm.StopPlatform}, distance: 1400},
	}
	got := mergeSameName(cs, sameNameGapM)
	if len(got) != 3 || got[0].stop.ID != 2 || got[2].stop.ID != 4 {
		t.Fatalf("merged = %+v", got)
	}
}
