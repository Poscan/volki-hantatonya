package assessment

import (
	"errors"
	"math"
	"reflect"
	"testing"
	"time"

	"surgut-transit/internal/model"
	"surgut-transit/internal/roadnet"
	"surgut-transit/pkg/geo"
	"surgut-transit/pkg/osm"
)

func TestScenarioMotionAndGPS(t *testing.T) {
	route, _ := scenarioFixture(t, false)
	start := time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)
	cfg := ScenarioConfig{TripID: "trip-1", PlannedAt: start, Seed: 7}
	normal, err := GenerateScenario(route, nil, cfg, DemoThresholdM)
	if err != nil || !normal.Report.Passed {
		t.Fatalf("baseline: %+v, %v", normal.Report, err)
	}
	cfg.Events = []ScenarioEvent{
		{Kind: EventGPSGap, At: 350 * time.Second, Duration: 20 * time.Second},
		{Kind: EventTraffic, At: 200 * time.Second, Duration: 50 * time.Second, Intensity: 0.5},
		{Kind: EventEarly, At: 0, Duration: 100 * time.Second, Intensity: 2},
		{Kind: EventDelay, At: 280 * time.Second, Duration: 75 * time.Second},
		{Kind: EventGPSNoise, At: 150 * time.Second, Duration: 20 * time.Second, Intensity: 20},
		{Kind: EventGPSSpike, At: 315 * time.Second, Intensity: 400, TripID: cfg.TripID},
	}
	trip, err := GenerateScenario(route, nil, cfg, DemoThresholdM)
	if err != nil {
		t.Fatal(err)
	}
	same, err := GenerateScenario(route, nil, cfg, DemoThresholdM)
	if err != nil || !reflect.DeepEqual(trip, same) {
		t.Fatalf("same seed produced different result: %v", err)
	}
	cfg.Seed++
	other, err := GenerateScenario(route, nil, cfg, DemoThresholdM)
	if err != nil || reflect.DeepEqual(trip.Telemetry, other.Telemetry) ||
		!reflect.DeepEqual(trip.Injected, other.Injected) {
		t.Fatalf("changing seed must affect only GPS coordinates and their analysis: %v", err)
	}
	if !reflect.DeepEqual(trip.Checkpoints, normal.Checkpoints) {
		t.Fatal("events changed the planned schedule")
	}
	if len(trip.Injected) != 6 || len(trip.Report.Deviations) != 0 {
		t.Fatalf("labels: %v, deviations: %v", trip.Injected, trip.Report.Deviations)
	}
	for i, want := range []struct {
		kind     string
		from, to int
	}{
		{EventEarly, 0, 50}, {EventGPSNoise, 100, 120}, {EventTraffic, 150, 250},
		{EventDelay, 280, 355}, {EventGPSSpike, 390, 390}, {EventGPSGap, 425, 445},
	} {
		e := trip.Injected[i]
		if e.TripID != cfg.TripID || e.Kind != want.kind || e.From.Sub(start).Seconds() != float64(want.from) ||
			e.To.Sub(start).Seconds() != float64(want.to) {
			t.Errorf("label %d: %+v", i, e)
		}
	}
	for i, s := range trip.Telemetry {
		seconds := s.At.Sub(start)
		if seconds >= 425*time.Second && seconds < 445*time.Second {
			t.Fatal("observation during GPS gap")
		}
		if i > 0 {
			gap := s.At.Sub(trip.Telemetry[i-1].At)
			if gap <= 0 || (seconds != 445*time.Second && gap > SampleInterval) {
				t.Fatalf("unexpected gap %s at %s", gap, seconds)
			}
		}
		switch {
		case seconds == 390*time.Second:
			want := normal.Telemetry[315/5].Position
			if d := geo.Distance(s.Position, want); math.Abs(d-400) > 1 {
				t.Fatalf("spike size = %.2f m", d)
			}
		case seconds == 100*time.Second:
			want := normal.Telemetry[150/5].Position
			if d := geo.Distance(s.Position, want); d <= 0 || d > 20.1 {
				t.Fatalf("noise size = %.2f m", d)
			}
		case seconds >= 280*time.Second && seconds < 355*time.Second:
			if s.SpeedKMH != 0 || s.Position != normal.Telemetry[280/5].Position {
				t.Fatalf("bus moved during delay: %+v", s)
			}
		case seconds == 155*time.Second:
			if s.Position == normal.Telemetry[200/5].Position || s.Position == normal.Telemetry[205/5].Position {
				t.Fatal("expected an interpolated traffic observation")
			}
		}
	}
	if got := trip.Telemetry[len(trip.Telemetry)-1].At.Sub(normal.Telemetry[len(normal.Telemetry)-1].At); got != 75*time.Second {
		t.Fatalf("final offset %s", got)
	}
}

func TestScenarioAffectsScheduleAssessment(t *testing.T) {
	route, _ := scenarioFixture(t, false)
	start := time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)
	for _, test := range []struct {
		event  ScenarioEvent
		status string
		first  time.Time
	}{
		{ScenarioEvent{Kind: EventDelay, Duration: 75 * time.Second}, "late", start.Add(75 * time.Second)},
		{ScenarioEvent{Kind: EventEarly, Duration: 100 * time.Second}, "early", start},
	} {
		cfg := ScenarioConfig{TripID: "trip", PlannedAt: start, Events: []ScenarioEvent{test.event}}
		trip, err := GenerateScenario(route, nil, cfg, DemoThresholdM)
		if err != nil {
			t.Fatal(err)
		}
		if !trip.Telemetry[0].At.Equal(test.first) || trip.Report.Stops[0].Status != test.status {
			t.Errorf("%s: first sample at %s, first stop %+v", test.event.Kind, trip.Telemetry[0].At, trip.Report.Stops[0])
		}
	}
}

func TestScenarioControlledDetour(t *testing.T) {
	route, graph := scenarioFixture(t, true)
	start := time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)
	cfg := ScenarioConfig{
		TripID: "detour-trip", PlannedAt: start,
		Events: []ScenarioEvent{{Kind: EventDeviation, Duration: 120 * time.Second, Intensity: 100}},
	}
	trip, err := GenerateScenario(route, graph, cfg, DemoThresholdM)
	if err != nil {
		t.Fatal(err)
	}
	end := int(120 * time.Second / SampleInterval)
	if distance, _ := nearest(route.Line.Points, trip.Telemetry[end].Position); distance > maxRoadSnapM {
		t.Fatalf("return finished %.2f m from route", distance)
	}
	for _, sample := range trip.Telemetry[:end+1] {
		onRoad := false
		for from, edges := range graph.Out {
			for _, edge := range edges {
				distance, _ := nearest([]geo.Point{graph.Points[from], graph.Points[edge.To]}, sample.Position)
				onRoad = onRoad || distance < 1
			}
		}
		if !onRoad {
			t.Fatalf("observation outside graph: %+v", sample)
		}
	}
	if len(trip.Injected) != 2 || trip.Injected[0].Kind != EventDeviation ||
		trip.Injected[1].Kind != EventReturn || !trip.Injected[1].From.Equal(trip.Telemetry[end].At) ||
		!trip.Injected[1].From.Equal(trip.Injected[1].To) || len(trip.Report.Deviations) != 1 {
		t.Fatalf("labels: %v, deviations: %v", trip.Injected, trip.Report.Deviations)
	}
	d := trip.Report.Deviations[0]
	detected := []TripEvent{{TripID: trip.ID, Event: Event{
		Kind: EventDeviation, From: trip.Telemetry[d.StartIndex].At, To: trip.Telemetry[d.EndIndex].At,
	}}}
	comparison := compareDeviations(detected, trip.Injected)
	if d.MaxDistanceM <= 100 || len(comparison.Matches) != 1 ||
		len(comparison.Missed) != 0 || len(comparison.FalsePositives) != 0 {
		t.Fatalf("detected: %+v, comparison: %+v", d, comparison)
	}

	_, routeOnly := scenarioFixture(t, false)
	for _, graph := range []*roadnet.Graph{nil, routeOnly} {
		if _, err := GenerateScenario(route, graph, cfg, DemoThresholdM); !errors.Is(err, ErrNoDetour) {
			t.Fatalf("absent detour: %v", err)
		}
	}
}

func TestScenarioRejectsInvalidEvents(t *testing.T) {
	route, graph := scenarioFixture(t, false)
	cfg := ScenarioConfig{TripID: "trip", PlannedAt: time.Now()}
	for _, events := range [][]ScenarioEvent{
		{{Kind: "unknown", Duration: SampleInterval}},
		{{Kind: EventGPSSpike, TripID: "another-trip"}},
		{{Kind: EventGPSSpike, At: time.Second}},
		{{Kind: EventGPSSpike, Duration: SampleInterval}},
		{{Kind: EventGPSNoise, Duration: time.Hour}},
		{{Kind: EventGPSGap, Duration: SampleInterval, Intensity: 2}},
		{{Kind: EventTraffic, Duration: SampleInterval, Intensity: 2}},
		{{Kind: EventTraffic, Duration: 20 * time.Second}, {Kind: EventDelay, At: SampleInterval, Duration: SampleInterval}},
	} {
		cfg.Events = events
		if _, err := GenerateScenario(route, graph, cfg, DemoThresholdM); err == nil {
			t.Errorf("accepted invalid events %+v", events)
		}
	}
}

func scenarioFixture(t *testing.T, detour bool) (*model.Route, *roadnet.Graph) {
	t.Helper()
	points := []geo.Point{
		{Lat: 61.25, Lon: 73.35}, {Lat: 61.25, Lon: 73.36}, {Lat: 61.25, Lon: 73.37},
		{Lat: 61.26, Lon: 73.37}, {Lat: 61.26, Lon: 73.35}, {Lat: 61.247, Lon: 73.355},
	}
	tags := map[string]string{"highway": "residential", "oneway": "yes"}
	data := &osm.Data{Nodes: make(map[int64]osm.Node), Ways: []osm.Way{
		{Nodes: []int64{1, 2, 3, 4, 5, 1}, Tags: tags},
	}}
	if detour {
		data.Ways = append(data.Ways, osm.Way{Nodes: []int64{1, 6, 2}, Tags: tags})
	}
	for i, p := range points {
		id := int64(i + 1)
		data.Nodes[id] = osm.Node{ID: id, Lat: p.Lat, Lon: p.Lon}
	}
	graph, err := roadnet.Build(data, geo.BBox{})
	if err != nil {
		t.Fatal(err)
	}
	line := geo.NewPolyline(append(points[:5:5], points[0]))
	return &model.Route{ID: "route", Line: line}, graph
}
