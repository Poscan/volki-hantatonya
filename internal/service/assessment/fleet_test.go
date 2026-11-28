package assessment

import (
	"reflect"
	"testing"
	"time"

	"surgut-transit/internal/model"
	"surgut-transit/pkg/geo"
)

func TestFleetResultContainsAllStreamedSamples(t *testing.T) {
	line := geo.NewPolyline([]geo.Point{
		{Lat: 61.25, Lon: 73.35}, {Lat: 61.25, Lon: 73.37},
		{Lat: 61.26, Lon: 73.37}, {Lat: 61.26, Lon: 73.35},
	})
	routes := []*model.Route{{ID: "42", Line: line}, {ID: "43", Line: line}}
	start := time.Date(2026, 11, 28, 8, 0, 0, 0, time.UTC)
	departures := []time.Time{start.Add(time.Minute), start, start.Add(2 * time.Minute)}
	run := NewFleetRun(routes, departures, nil)
	first := run.Advance(start)
	another := NewFleetRun(routes, departures, nil).Advance(start)
	if first.Done || first.CompletedAt != nil || first.RunID == "" || first.RunID == another.RunID ||
		first.Plans[0].ID == another.Plans[0].ID || first.Plans[0].VehicleID == another.Plans[0].VehicleID {
		t.Fatal("invalid initial frame or identifiers reused across runs")
	}
	if _, ready := run.Result(); ready {
		t.Fatal("result published before the final frame")
	}
	for i, update := range first.Updates {
		if update.Status != "waiting" || len(update.Samples) != 0 {
			t.Fatalf("unexpected update before departure for bus %d", i+1)
		}
	}

	frame := first
	streamed := make(map[string][]Sample, len(departures))
	for at := start.Add(90 * time.Second); !frame.Done && at.Before(start.Add(time.Hour)); at = at.Add(time.Minute) {
		frame = run.Advance(at)
		if frame.RunID != first.RunID || len(frame.Plans) != 0 {
			t.Fatal("inconsistent run identity or repeated plans")
		}
		for _, update := range frame.Updates {
			streamed[update.ID] = append(streamed[update.ID], update.Samples...)
		}
	}
	result, ready := run.Result()
	if !ready || !frame.Done || frame.CompletedAt == nil || !result.CompletedAt.Equal(*frame.CompletedAt) ||
		result.RunID != first.RunID || !reflect.DeepEqual(result.Plans, first.Plans) || len(result.Trips) != len(departures) {
		t.Fatal("incomplete final result")
	}
	var last time.Time
	for i, trip := range result.Trips {
		plan, route := result.Plans[i], routes[i%len(routes)]
		single := Demo(route, plan.Scenario, departures[i], DemoThresholdM, nil)
		if trip.ID != plan.ID || trip.Status != "completed" || trip.Comparison == nil ||
			!plan.PlannedAt.Equal(departures[i]) || plan.RouteID != route.ID ||
			!reflect.DeepEqual(trip.Samples, streamed[trip.ID]) || !reflect.DeepEqual(trip.Samples, single.Telemetry) ||
			!reflect.DeepEqual(trip.Report, single.Report) || !reflect.DeepEqual(trip.Injected, single.Injected) {
			t.Fatalf("incorrect final result for %s", trip.ID)
		}
		if at := trip.Samples[len(trip.Samples)-1].At; at.After(last) {
			last = at
		}
	}
	if !result.CompletedAt.Equal(last) || !frame.At.After(last) {
		t.Fatalf("expected completion at last observation %s before the final frame %s", last, frame.At)
	}
}
