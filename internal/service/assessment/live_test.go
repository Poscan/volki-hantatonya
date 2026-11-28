package assessment

import (
	"reflect"
	"testing"
	"time"

	"surgut-transit/internal/model"
	"surgut-transit/pkg/geo"
)

func TestLiveDemo(t *testing.T) {
	t.Parallel()
	line := geo.NewPolyline([]geo.Point{
		{Lat: 61.25, Lon: 73.35}, {Lat: 61.25, Lon: 73.37},
		{Lat: 61.26, Lon: 73.37}, {Lat: 61.26, Lon: 73.35},
		{Lat: 61.25, Lon: 73.35},
	})
	routes := []*model.Route{{ID: "42", Line: line}, {ID: "43", Line: line}}
	start := time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)
	demo := NewLiveDemo(routes, start)
	withoutLabels := NewLiveDemo(routes, start)
	for i := range withoutLabels.trips {
		withoutLabels.trips[i].labels = nil
	}
	initial := demo.Advance(start)
	if initial.Done || len(initial.Plans) != 3 || len(initial.Updates) != 3 {
		t.Fatalf("initial frame: %+v", initial)
	}
	withoutLabels.Advance(start)
	if initial.Updates[0].Status != "running" || initial.Updates[1].Status != "waiting" ||
		initial.Updates[2].Status != "running" {
		t.Fatalf("initial states: %+v", initial.Updates)
	}
	plans, counts := map[string]TripPlan{}, map[string]int{}
	vehicles := map[string]bool{}
	for _, plan := range initial.Plans {
		if _, duplicate := plans[plan.ID]; duplicate || vehicles[plan.VehicleID] || len(plan.Checkpoints) == 0 {
			t.Fatalf("unexpected trip plan: %+v", plan)
		}
		plans[plan.ID], vehicles[plan.VehicleID] = plan, true
	}
	for _, update := range initial.Updates {
		counts[update.ID] = len(update.Samples)
		if update.Comparison != nil || update.Injected != nil || update.Report.Passed ||
			update.Report.Stops[0].Status != "pending" {
			t.Fatalf("premature result: %+v", update)
		}
	}

	concurrent, liveDeviation := false, false
	completed := map[string]bool{}
	for at := start.Add(SampleInterval); at.Before(start.Add(time.Hour)); at = at.Add(SampleInterval) {
		frame := demo.Advance(at)
		unlabelled := withoutLabels.Advance(at)
		running := 0
		for i, update := range frame.Updates {
			if !reflect.DeepEqual(update.Report, unlabelled.Updates[i].Report) {
				t.Fatalf("labels altered detector report for %s", update.ID)
			}
			if completed[update.ID] {
				t.Fatalf("repeated final update for %s", update.ID)
			}
			for _, sample := range update.Samples {
				if !sample.At.Equal(at) {
					t.Fatalf("unexpected sample time %s at clock %s", sample.At, at)
				}
				counts[update.ID]++
			}
			if update.Status == "running" {
				running++
				liveDeviation = liveDeviation || len(update.Report.Deviations) > 0
				if update.Injected != nil || update.Comparison != nil || update.Report.Passed {
					t.Fatalf("premature result: %+v", update)
				}
				continue
			}
			completed[update.ID] = true
			plan := plans[update.ID]
			legacy := Demo(&model.Route{ID: plan.RouteID, Line: line}, plan.Scenario, plan.PlannedAt, DemoThresholdM)
			if !reflect.DeepEqual(update.Report, legacy.Report) || counts[update.ID] != len(legacy.Telemetry) {
				t.Fatalf("stream and single trip differ for %s", update.ID)
			}
			comparison := update.Comparison
			if comparison == nil || len(comparison.Missed) != 0 || len(comparison.FalsePositives) != 0 {
				t.Fatalf("unexpected comparison for %s: %+v", update.ID, comparison)
			}
			if plan.Scenario == Normal && (!update.Report.Passed || len(comparison.Matches) != 0) {
				t.Fatalf("normal trip failed: %+v", update)
			}
			if plan.Scenario == Incidents && (update.Report.Passed || len(comparison.Matches) != 2+len(plan.Checkpoints) ||
				len(unlabelled.Updates[i].Comparison.FalsePositives) != 2+len(plan.Checkpoints)) {
				t.Fatalf("incident trip got unexpected verdict or comparison: %+v", update)
			}
		}
		concurrent = concurrent || running == 3
		if frame.Done {
			break
		}
	}
	if !concurrent || !liveDeviation || len(completed) != len(plans) {
		t.Fatalf("concurrent=%v liveDeviation=%v completed=%v", concurrent, liveDeviation, completed)
	}
}

func TestCompareDeviations(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)
	event := func(trip, kind string, from, to int) TripEvent {
		return TripEvent{TripID: trip, Event: Event{
			Kind: kind, From: start.Add(time.Duration(from) * time.Second), To: start.Add(time.Duration(to) * time.Second),
		}}
	}
	first := event("a", deviationKind, 0, 10)
	second := event("a", deviationKind, 10, 20)
	wide := event("a", deviationKind, 5, 15)
	narrow := event("a", deviationKind, 1, 2)
	nonoverlap := event("a", deviationKind, 21, 30)
	wrongTrip := event("b", deviationKind, 1, 2)
	spike := event("a", "gps_spike", 21, 30)
	missed := event("c", deviationKind, 5, 15)
	result := CompareEvents(
		[]TripEvent{wide, narrow, nonoverlap, wrongTrip, spike},
		[]TripEvent{first, second, missed, spike},
	)
	if !reflect.DeepEqual(result.Matches, []EventMatch{{Detected: narrow, Label: first}, {Detected: wide, Label: second}}) ||
		!reflect.DeepEqual(result.Missed, []TripEvent{missed}) ||
		!reflect.DeepEqual(result.FalsePositives, []TripEvent{nonoverlap, wrongTrip}) {
		t.Fatalf("unexpected matching: %+v", result)
	}
	// Closed intervals share an endpoint. A duplicate detection cannot claim
	// the same label even though it also intersects.
	touch := event("a", deviationKind, 20, 25)
	result = CompareEvents([]TripEvent{touch, touch}, []TripEvent{second})
	if len(result.Matches) != 1 || len(result.FalsePositives) != 1 || len(result.Missed) != 0 {
		t.Fatalf("unexpected boundary matching: %+v", result)
	}
}

func TestGPSArtifactsAloneDoNotCountAsDeviations(t *testing.T) {
	a, b := geo.Point{Lat: 61.25, Lon: 73.35}, geo.Point{Lat: 61.26, Lon: 73.35}
	off := geo.Point{Lat: 61.25, Lon: 73.37}
	start := time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)
	analyzer := newAnalyzer(geo.NewPolyline([]geo.Point{a, b}), nil, nil, DefaultRules())
	analyzer.Add(Sample{At: start, Position: a})
	analyzer.Add(Sample{At: start.Add(SampleInterval), Position: off})
	analyzer.Add(Sample{At: start.Add(5 * SampleInterval), Position: a})
	if len(analyzer.Report(true).Deviations) != 0 {
		t.Fatal("an isolated outlier followed by a GPS gap was recorded as a deviation")
	}
}
