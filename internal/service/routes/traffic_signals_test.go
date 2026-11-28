package routes

import (
	"math"
	"slices"
	"testing"

	"surgut-transit/internal/model"
	"surgut-transit/internal/roadnet"
	"surgut-transit/internal/trafficsignal"
	"surgut-transit/pkg/geo"
	"surgut-transit/pkg/osm"
)

func TestMatchTrafficSignals(t *testing.T) {
	a := geo.Point{Lat: 61.25, Lon: 73.30}
	b := geo.Point{Lat: 61.25, Lon: 73.301}
	c := geo.Point{Lat: 61.25, Lon: 73.302}
	nearby := geo.Point{Lat: 61.25006, Lon: 73.301}
	graph := &roadnet.Graph{
		Points: []geo.Point{a, b, c, nearby},
		OSMIDs: []int64{1, 2, 3, 4},
		Out: [][]roadnet.Edge{
			{{To: 1, Forward: true}},
			{{To: 0}, {To: 2, Forward: true}},
			{{To: 1}},
			nil,
		},
	}
	signals := []osm.Node{
		{ID: 2, Lat: b.Lat, Lon: b.Lon, SignalDirection: "forward"},
		{ID: 3, Lat: c.Lat, Lon: c.Lon},
		{ID: 4, Lat: nearby.Lat, Lon: nearby.Lon},
		{ID: 1, Lat: a.Lat, Lon: a.Lon},
	}
	matcher := NewSignalMatcher(graph, signals)
	r := &model.Route{Line: geo.NewPolyline([]geo.Point{a, b, c, b, a, b, c, b, a})}
	matcher.Match(r, false)
	var want []model.SignalPass
	for _, i := range []int{0, 1, 2, 4, 5, 6} {
		id := map[geo.Point]int64{a: 1, b: 2, c: 3}[r.Line.Points[i]]
		want = append(want, model.SignalPass{Distance: r.Line.Cum[i], Offset: trafficsignal.Offset(id)})
	}
	if !slices.Equal(r.Signals, want) {
		t.Fatalf("graph passes: got %+v, want %+v", r.Signals, want)
	}

	r = &model.Route{Line: geo.NewPolyline([]geo.Point{a, c, a})}
	matcher.Match(r, true)
	if len(r.Signals) != 3 || r.Signals[0].Distance != 0 ||
		r.Signals[1].Offset != trafficsignal.Offset(2) || math.Abs(r.Signals[1].Distance-r.Length()/4) > 0.01 ||
		r.Signals[2].Offset != trafficsignal.Offset(3) || r.Signals[2].Distance != r.Line.Cum[1] {
		t.Fatalf("imported passes: %+v", r.Signals)
	}

	NewSignalMatcher(graph, nil).Match(r, true)
	if len(r.Signals) != 0 {
		t.Fatalf("matches without traffic-signal data: %+v", r.Signals)
	}
}
