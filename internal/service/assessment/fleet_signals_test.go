package assessment

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"surgut-transit/internal/model"
	"surgut-transit/internal/service/routes"
	"surgut-transit/internal/trafficsignal"
	"surgut-transit/pkg/geo"
	"surgut-transit/pkg/osm"
)

func TestFleetSignalWaitAffectsPlanAndIndependentReference(t *testing.T) {
	start := time.Date(2026, 11, 28, 8, 0, 0, 0, time.UTC)
	route, graph := scenarioFixture(t, false)
	var distances []float64
	plainStops, _ := generateBaseline(route, start, &distances)
	route.Signals = []model.SignalPass{{Distance: distances[4]}} // red at t=20, green at t=30
	events := [][]ScenarioEvent{
		nil,
		{{Kind: EventDelay, Duration: 75 * time.Second}},
		{{Kind: EventGPSGap, At: 20 * time.Second, Duration: 20 * time.Second}},
	}
	options := FleetScenarioOptions{TrafficSignals: true}
	finish := func(rules Rules) FleetResult {
		run, err := NewScenarioFleetRun(
			[]*model.Route{route}, []time.Time{start, start, start}, graph, events, 42, rules, options,
		)
		if err != nil {
			t.Fatal(err)
		}
		if frame := run.Advance(start.Add(time.Hour)); !frame.Done {
			t.Fatal("fleet did not finish")
		}
		result, ok := run.Result()
		if !ok {
			t.Fatal("fleet result unavailable")
		}
		return result
	}
	result := finish(DefaultRules())
	clean, late, gap := result.Trips[0], result.Trips[1], result.Trips[2]
	greenAt := start.Add(30 * time.Second)
	atSignal, _ := route.Line.At(distances[4])
	var stoppedAt []time.Time
	for i, s := range clean.Samples {
		if i > 0 && (!s.At.After(clean.Samples[i-1].At) || s.At.Sub(clean.Samples[i-1].At) > SampleInterval) {
			t.Fatalf("unexpected GPS interval at %v", s.At)
		}
		if s.Position == atSignal && !s.At.After(greenAt) {
			if s.SpeedKMH != 0 {
				t.Fatalf("bus is moving at a blocked signal: %+v", s)
			}
			stoppedAt = append(stoppedAt, s.At)
		}
	}
	if want := []time.Time{start.Add(20 * time.Second), start.Add(25 * time.Second), greenAt}; !reflect.DeepEqual(stoppedAt, want) {
		t.Fatalf("observed hold %v, want %v", stoppedAt, want)
	}
	if !clean.Report.Passed || len(clean.Injected) != 0 || len(clean.Report.Gaps) != 0 ||
		*clean.Report.SignalWait != (SignalWait{Matched: true, PlannedSeconds: 10, ActualSeconds: 10}) ||
		!result.Plans[0].Checkpoints[0].Planned.Equal(plainStops[0].Planned.Add(10*time.Second)) {
		t.Fatalf("clean trip: %+v; labels %+v", clean.Report, clean.Injected)
	}
	if late.Report.Passed || *late.Report.SignalWait != (SignalWait{Matched: true, PlannedSeconds: 10}) ||
		late.Report.Stops[0].DeltaSeconds != 65 || len(late.Comparison.Matches) != len(plainStops) {
		t.Fatalf("late trip: %+v; comparison %+v", late.Report, late.Comparison)
	}
	relaxed := DefaultRules()
	relaxed.LateSeconds = 90
	reclassified := finish(relaxed).Trips[1]
	if !reclassified.Report.Passed || !reflect.DeepEqual(reclassified.Injected, late.Injected) ||
		!reflect.DeepEqual(reclassified.Samples, late.Samples) {
		t.Fatal("detector rules changed the generated GPS or reference")
	}
	if !reflect.DeepEqual(gap.Report.SignalWait, clean.Report.SignalWait) || len(gap.Report.Gaps) != 1 ||
		len(gap.Injected) != 1 || gap.Injected[0].Kind != EventGPSGap ||
		!gap.Injected[0].From.Equal(start.Add(20*time.Second)) || !gap.Injected[0].To.Equal(start.Add(50*time.Second)) {
		t.Fatalf("GPS gap did not use the physical timeline: %+v / %+v", gap.Report, gap.Injected)
	}
}

func TestSignalWaitBesideStopIsNotService(t *testing.T) {
	start := time.Date(2026, 11, 28, 8, 0, 0, 0, time.UTC)
	route, graph := scenarioFixture(t, false)
	stopDistance := route.Length() / 4
	route.Stops = []model.Stop{{Name: "Stop after lights", Distance: stopDistance}}
	// Just before the stop, at a red light with a long enough wait to fail
	// under the default early-arrival allowance if chosen as a stop visit.
	distance := stopDistance - 12
	var distances []float64
	_, samples := generateBaseline(route, start, &distances)
	next := slices.IndexFunc(distances, func(d float64) bool { return d > distance })
	phaseAtCrossing := samples[next-1].At.Add(time.Second)
	route.Signals = []model.SignalPass{{Distance: distance, Offset: 56 - int(phaseAtCrossing.Unix()%60)}}
	run, err := NewScenarioFleetRun([]*model.Route{route}, []time.Time{start}, graph, [][]ScenarioEvent{nil},
		0, DefaultRules(), FleetScenarioOptions{TrafficSignals: true})
	if err != nil {
		t.Fatal(err)
	}
	run.Advance(start.Add(time.Hour))
	result, _ := run.Result()
	report := result.Trips[0].Report
	if report.SignalWait.ActualSeconds <= 30 || !report.Passed || report.Stops[0].DeltaSeconds != 0 {
		t.Fatalf("a nearby signal affected service recognition: %+v; wait %+v", report, report.SignalWait)
	}
}

func TestFleetDetourUsesSignalsOnItsDirectedPath(t *testing.T) {
	route, graph := scenarioFixture(t, true)
	cfg := ScenarioConfig{
		TripID: "detour", PlannedAt: time.Date(2026, 11, 28, 8, 0, 0, 0, time.UTC),
		Events: []ScenarioEvent{{Kind: EventDeviation, Duration: 120 * time.Second, Intensity: 100}},
	}
	detourSignal := graph.Points[slices.Index(graph.OSMIDs, 6)]
	bare, err := generateScenario(route, graph, cfg, DemoThresholdM, FleetScenarioOptions{})
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(bare.Telemetry, func(s Sample) bool { return geo.Distance(s.Position, detourSignal) < 0.01 })
	if i < 0 {
		t.Fatal("detour did not pass its signal")
	}
	at := bare.Telemetry[i].At
	wait := trafficsignal.WaitUntilGreen(at, trafficsignal.Offset(6))
	if wait == 0 {
		cfg.PlannedAt = cfg.PlannedAt.Add(30 * time.Second)
		at = at.Add(30 * time.Second)
		wait = trafficsignal.WaitUntilGreen(at, trafficsignal.Offset(6))
	}
	var distances []float64
	_, nominal := generateBaseline(route, cfg.PlannedAt, &distances)
	route.Signals = []model.SignalPass{{Distance: distances[10], Offset: -int(nominal[10].At.Unix() % 60)}}
	matcher := routes.NewSignalMatcher(graph, []osm.Node{{ID: 6}})
	active, err := generateScenario(route, graph, cfg, DemoThresholdM, FleetScenarioOptions{TrafficSignals: true, SignalMatcher: matcher})
	if err != nil {
		t.Fatal(err)
	}
	returnAt := cfg.PlannedAt.Add(cfg.Events[0].Duration + wait)
	if wait == 0 || *active.signalWait != (SignalWait{Matched: true, PlannedSeconds: 30, ActualSeconds: wait.Seconds()}) ||
		!active.Injected[0].To.Equal(returnAt) || !active.Injected[1].From.Equal(returnAt) {
		t.Fatalf("wait %+v, expected actual %v; labels %+v", active.signalWait, wait, active.Injected)
	}
}
