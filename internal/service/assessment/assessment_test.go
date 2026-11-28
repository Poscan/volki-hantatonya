package assessment

import (
	"testing"
	"time"

	"surgut-transit/internal/model"
	"surgut-transit/internal/roadnet"
	"surgut-transit/pkg/geo"
	"surgut-transit/pkg/osm"
)

func TestDemoScenarios(t *testing.T) {
	line := geo.NewPolyline([]geo.Point{
		{Lat: 61.25, Lon: 73.35}, {Lat: 61.25, Lon: 73.37},
		{Lat: 61.26, Lon: 73.37}, {Lat: 61.26, Lon: 73.35},
		{Lat: 61.25, Lon: 73.35},
	})
	route := &model.Route{ID: "42", Line: line}
	start := time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)

	normal := Demo(route, Normal, start, 65, nil)
	if report := normal.Report; !report.Passed || report.Visited != 3 || len(report.Deviations) != 0 {
		t.Fatalf("normal report: %+v", report)
	}

	incidents := Demo(route, Incidents, start, 65, nil)
	if report := incidents.Report; report.Passed || len(report.Deviations) != 0 ||
		report.Stops[0].Status != "late" {
		t.Fatalf("incident report: %+v", report)
	}
	if len(incidents.Injected) != 3+len(normal.Report.Stops) || len(incidents.Telemetry) != len(normal.Telemetry)-3 {
		t.Fatalf("unexpected injected events %+v", incidents.Injected)
	}
}

func TestDemoDetourUsesDirectedRoadsAndReturnsToRoute(t *testing.T) {
	origin := geo.Point{Lat: 61.25, Lon: 73.35}
	points := make([]geo.Point, 10)
	data := &osm.Data{Nodes: make(map[int64]osm.Node)}
	var mainRoad []int64
	for i := range points {
		point := shift(origin, float64(i)*500, 0)
		id := int64(i + 1)
		points[i] = point
		mainRoad = append(mainRoad, id)
		data.Nodes[id] = osm.Node{ID: id, Lat: point.Lat, Lon: point.Lon}
	}
	for i, north := range []float64{2100, 2400} {
		point := shift(origin, north, 280)
		id := int64(i + 11)
		data.Nodes[id] = osm.Node{ID: id, Lat: point.Lat, Lon: point.Lon}
	}
	tags := map[string]string{"highway": "residential", "oneway": "yes"}
	data.Ways = []osm.Way{{Nodes: mainRoad, Tags: map[string]string{"highway": "residential"}}, {Nodes: []int64{5, 11, 12, 6}, Tags: tags}}
	graph, err := roadnet.Build(data, geo.BBox{})
	if err != nil {
		t.Fatal(err)
	}
	line := geo.NewPolyline(points)
	route := &model.Route{ID: "road-demo", Line: line, Stops: []model.Stop{
		{Name: "Перед объездом", Distance: line.Cum[2], Position: points[2]},
		{Name: "После объезда", Distance: line.Cum[7], Position: points[7]},
	}}
	trip := Demo(route, Incidents, time.Unix(0, 0), DemoThresholdM, graph)
	var detour, rejoin Event
	for _, event := range trip.Injected {
		switch event.Kind {
		case deviationKind:
			detour = event
		case EventReturn:
			rejoin = event
		}
	}
	if detour.From.IsZero() || !rejoin.From.Equal(detour.To) || len(trip.Report.Deviations) != 1 {
		t.Fatalf("want one detour and return, labels=%+v detected=%+v", trip.Injected, trip.Report.Deviations)
	}
	if len(trip.RoadDetours) != 1 {
		t.Fatalf("expected a saved road geometry, got %+v", trip.RoadDetours)
	}
	geometry := trip.RoadDetours[0]
	if !geometry.From.Equal(detour.From) || !geometry.To.Equal(rejoin.From) || len(geometry.Path) < 4 ||
		geometry.Path[0] != geometry.Path[len(geometry.Path)-1] {
		t.Fatalf("unexpected geometry for the road loop: %+v", geometry)
	}
	var offRoute bool
	for _, sample := range trip.Telemetry {
		if sample.At.Before(detour.From) || sample.At.After(detour.To) {
			continue
		}
		distance, _ := nearest(points, sample.Position)
		offRoute = offRoute || distance > DemoThresholdM
		if sample.At.Equal(rejoin.From) && distance > 1 {
			t.Fatalf("did not rejoin route: %.2f m", distance)
		}
		if _, ok := anchorOnRoad(graph, sample); !ok {
			t.Fatalf("observation outside the directed road network: %+v", sample)
		}
	}
	comparison := CompareTrip(trip.ID, trip.Report, trip.Telemetry, trip.Injected)
	if !offRoute || len(comparison.Missed) != 0 || len(comparison.FalsePositives) != 0 {
		t.Fatalf("off-route observation=%t, comparison=%+v", offRoute, comparison)
	}
}

func TestOneDwellDoesNotCountAsTwoVisits(t *testing.T) {
	position := geo.Point{Lat: 61.25, Lon: 73.35}
	other := geo.Point{Lat: 61.26, Lon: 73.35}
	path := geo.NewPolyline([]geo.Point{position, other, position})
	start := time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)
	second := start.Add(2 * time.Minute)
	stops := []Checkpoint{
		{Name: "Первый проезд", Position: position, Planned: start},
		{Name: "Второй проезд", Position: position, Planned: second},
	}
	samples := []Sample{
		{At: start, Position: position},
		{At: start.Add(SampleInterval), Position: position},
		{At: start.Add(2 * SampleInterval), Position: other, SpeedKMH: 25},
		{At: second, Position: position},
	}
	report := Analyze(path, nil, stops, samples, 65)
	if !report.Passed || report.Visited != 2 || !report.Stops[1].Actual.Equal(second) {
		t.Fatalf("report: %+v", report)
	}
}

func TestLongGPSGapDoesNotJoinExcursions(t *testing.T) {
	a, b := geo.Point{Lat: 61.25, Lon: 73.35}, geo.Point{Lat: 61.26, Lon: 73.35}
	off := geo.Point{Lat: 61.25, Lon: 73.37}
	start := time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)
	var samples []Sample
	for _, s := range []int{0, 5, 10, 40, 45, 50} {
		samples = append(samples, Sample{At: start.Add(time.Duration(s) * time.Second), Position: off})
	}
	report := Analyze(geo.NewPolyline([]geo.Point{a, b}), nil, nil, samples, 65)
	if len(report.Deviations) != 2 || report.Deviations[0].EndIndex != 2 || report.Deviations[1].StartIndex != 3 {
		t.Fatalf("deviations: %+v", report.Deviations)
	}
}

func TestNearbyStopsCanHaveSeparateDwells(t *testing.T) {
	a := geo.Point{Lat: 61.25, Lon: 73.35}
	b := geo.Point{Lat: 61.25015, Lon: 73.35}
	start := time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)
	second := start.Add(2 * SampleInterval)
	stops := []Checkpoint{{Name: "A", Position: a, Planned: start}, {Name: "B", Position: b, Planned: second}}
	samples := []Sample{
		{At: start, Position: a},
		{At: start.Add(SampleInterval), Position: a},
		{At: second, Position: b},
		{At: second.Add(SampleInterval), Position: b},
	}
	report := Analyze(geo.NewPolyline([]geo.Point{a, b}), nil, stops, samples, 65)
	if !report.Passed || report.Visited != 2 || !report.Stops[1].Actual.Equal(second) {
		t.Fatalf("report: %+v", report)
	}
}
