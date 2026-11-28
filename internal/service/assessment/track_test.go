package assessment

import (
	"math"
	"reflect"
	"testing"
	"time"

	"surgut-transit/pkg/geo"
)

func TestSmoothingPreservesRawObservations(t *testing.T) {
	origin := geo.Point{Lat: 61.25, Lon: 73.35}
	start := time.Unix(0, 0)
	path := geo.NewPolyline([]geo.Point{origin, shift(origin, 200, 0)})
	raw := []Sample{
		{At: start, Position: origin},
		{At: start.Add(5 * time.Second), Position: shift(origin, 40, 12), SpeedKMH: 25, Bearing: 15},
		{At: start.Add(10 * time.Second), Position: shift(origin, 80, 0)},
		{At: start.Add(15 * time.Second), Position: shift(origin, 100, 350)},
		{At: start.Add(20 * time.Second), Position: shift(origin, 120, 0)},
	}
	original := append([]Sample(nil), raw...)
	a := newAnalyzer(path, nil, nil, DefaultRules())
	for _, sample := range raw {
		a.Add(sample)
	}
	report := a.Report(true)
	if !reflect.DeepEqual(raw, original) || len(report.Deviations) != 0 {
		t.Fatalf("raw=%+v, deviations=%+v", raw, report.Deviations)
	}
	smoothed := a.observed[1]
	if got := geo.Distance(smoothed.Position, shift(origin, 40, 0)); got < 8 || got > 10 {
		t.Errorf("expected 12 m of jitter to be reduced to 9 m, got %.2f m", got)
	}
	if smoothed.At != raw[1].At || smoothed.SpeedKMH != raw[1].SpeedKMH || smoothed.Bearing != raw[1].Bearing {
		t.Errorf("smoothing changed GPS metadata: %+v", smoothed)
	}
	if got := geo.Distance(a.observed[3].Position, shift(origin, 100, 0)); got > 1 {
		t.Errorf("spike remained after smoothing: %.2f m", got)
	}
}

func TestShortGPSGapInterpolation(t *testing.T) {
	origin := geo.Point{Lat: 61.25, Lon: 73.35}
	path := geo.NewPolyline([]geo.Point{shift(origin, -200, 0), shift(origin, 200, 0)})
	start := time.Unix(0, 0)
	off := shift(origin, 0, 105)
	within := shift(origin, 0, 95)
	rules := DefaultRules()
	if rules.ThresholdM != 100 {
		t.Fatalf("default route tolerance = %g m, want 100 m", rules.ThresholdM)
	}
	for _, tc := range []struct {
		name       string
		gap        time.Duration
		from, to   geo.Point
		deviations int
		gaps       int
	}{
		{"same side at maximum gap", MaxSampleGap, off, off, 1, 0},
		{"inside default tolerance", MaxSampleGap, within, within, 0, 0},
		{"opposite side crosses route", 10 * time.Second, off, shift(origin, 0, -105), 0, 0},
		{"past maximum gap", MaxSampleGap + time.Nanosecond, off, off, 0, 1},
		{"below minimum duration", 10*time.Second - time.Nanosecond, off, off, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := []Sample{{At: start, Position: tc.from}, {At: start.Add(tc.gap), Position: tc.to}}
			report, err := AnalyzeWithRules(path, nil, nil, raw, rules)
			if err != nil || len(report.Deviations) != tc.deviations || len(report.Gaps) != tc.gaps {
				t.Fatalf("report=%+v, err=%v", report, err)
			}
			if tc.deviations > 0 && (report.Deviations[0].StartIndex != 0 || report.Deviations[0].EndIndex != 1) {
				t.Fatalf("deviation must use raw indices: %+v", report.Deviations)
			}
		})
	}
}

func TestStreamingExcursionsNextToSignalLoss(t *testing.T) {
	origin := geo.Point{Lat: 61.25, Lon: 73.35}
	path := geo.NewPolyline([]geo.Point{origin, shift(origin, 200, 0)})
	start := time.Unix(0, 0)
	off := shift(origin, 0, 140)
	rules := DefaultRules()
	raw := []Sample{
		{At: start, Position: origin},
		{At: start.Add(5 * time.Second), Position: shift(origin, 0, 340)},
		{At: start.Add(10 * time.Second), Position: origin},
		{At: start.Add(15 * time.Second), Position: off},
		{At: start.Add(20 * time.Second), Position: off},
		{At: start.Add(25 * time.Second), Position: off},
		{At: start.Add(45 * time.Second), Position: off},
		{At: start.Add(50 * time.Second), Position: off},
		{At: start.Add(55 * time.Second), Position: off},
		{At: start.Add(60 * time.Second), Position: origin},
	}
	stream, err := NewAnalyzer(path, nil, nil, rules)
	if err != nil {
		t.Fatal(err)
	}
	for _, sample := range raw[:7] {
		stream.Add(sample)
	}
	progress := stream.Report(false)
	gap := Gap{BeforeIndex: 5, AfterIndex: 6, From: raw[5].At, To: raw[6].At}
	if len(progress.Deviations) != 1 || progress.Deviations[0].StartIndex != 3 ||
		progress.Deviations[0].EndIndex != 5 || !reflect.DeepEqual(progress.Gaps, []Gap{gap}) {
		t.Fatalf("report immediately after the gap: %+v", progress)
	}
	for _, sample := range raw[7:] {
		stream.Add(sample)
	}
	finished := stream.Report(true)
	if len(finished.Deviations) != 2 || finished.Deviations[1].StartIndex != 6 ||
		finished.Deviations[1].EndIndex != 8 || !reflect.DeepEqual(finished.Gaps, []Gap{gap}) {
		t.Fatalf("final report: %+v", finished)
	}
	batch, err := AnalyzeWithRules(path, nil, nil, raw, rules)
	if err != nil || !reflect.DeepEqual(finished, batch) {
		t.Fatalf("stream and batch differ: stream=%+v batch=%+v err=%v", finished, batch, err)
	}
}

func TestDeviationPlannedSectionAcrossCircuitSeam(t *testing.T) {
	origin := geo.Point{Lat: 61.25, Lon: 73.35}
	path := geo.NewPolyline([]geo.Point{
		origin, shift(origin, 300, 0), shift(origin, 300, 300), shift(origin, 0, 300), origin,
	})
	start := time.Unix(0, 0)
	raw := []Sample{
		{At: start, Position: shift(origin, 0, 100)},
		{At: start.Add(SampleInterval), Position: shift(origin, -140, 40)},
		{At: start.Add(2 * SampleInterval), Position: shift(origin, -160, -160)},
		{At: start.Add(3 * SampleInterval), Position: shift(origin, 40, -140)},
		{At: start.Add(4 * SampleInterval), Position: shift(origin, 100, 0)},
	}
	report := Analyze(path, nil, nil, raw, DemoThresholdM)
	if len(report.Deviations) != 1 {
		t.Fatalf("deviations: %+v", report.Deviations)
	}
	d := report.Deviations[0]
	if d.Street != "" || d.StartIndex != 1 || d.EndIndex != 3 {
		t.Fatalf("unexpected deviation: %+v", d)
	}
	for _, want := range []struct {
		planned *PlannedRoutePosition
		index   int
		point   geo.Point
	}{
		{d.PlannedStart, d.StartIndex, shift(origin, 0, 40)},
		{d.PlannedPeak, 2, origin},
		{d.PlannedEnd, d.EndIndex, shift(origin, 40, 0)},
	} {
		if want.planned == nil || want.planned.SampleIndex != want.index ||
			geo.Distance(want.planned.Position, want.point) > 0.1 {
			t.Fatalf("planned projection = %+v, want point %+v for sample %d", want.planned, want.point, want.index)
		}
	}
	if d.PlannedStart.SegmentIndex != 3 || d.PlannedEnd.SegmentIndex != 0 ||
		math.Abs(d.PlannedStart.DistanceM-(path.Length()-40)) > 0.1 || math.Abs(d.PlannedEnd.DistanceM-40) > 0.1 {
		t.Fatalf("incorrect progress across the seam: %+v → %+v", d.PlannedStart, d.PlannedEnd)
	}
}

func TestDeviationPlannedSectionOnSharedReturnLeg(t *testing.T) {
	origin := geo.Point{Lat: 61.25, Lon: 73.35}
	path := geo.NewPolyline([]geo.Point{origin, shift(origin, 300, 0), origin})
	start := time.Unix(0, 0)
	raw := []Sample{
		{At: start, Position: shift(origin, 200, 130), SpeedKMH: 30, Bearing: 180},
		{At: start.Add(SampleInterval), Position: shift(origin, 150, 130), SpeedKMH: 30, Bearing: 180},
		{At: start.Add(2 * SampleInterval), Position: shift(origin, 100, 130), SpeedKMH: 30, Bearing: 180},
	}
	report := Analyze(path, nil, nil, raw, DemoThresholdM)
	if len(report.Deviations) != 1 {
		t.Fatalf("deviations: %+v", report.Deviations)
	}
	d := report.Deviations[0]
	if d.PlannedStart == nil || d.PlannedEnd == nil || d.PlannedStart.SegmentIndex != 1 || d.PlannedEnd.SegmentIndex != 1 ||
		math.Abs(d.PlannedStart.DistanceM-400) > 0.1 || math.Abs(d.PlannedEnd.DistanceM-500) > 0.1 {
		t.Fatalf("return leg projections: %+v → %+v", d.PlannedStart, d.PlannedEnd)
	}
}

func TestZeroDurationStillRequiresTwoDistinctOffRouteObservations(t *testing.T) {
	origin := geo.Point{Lat: 61.25, Lon: 73.35}
	path := geo.NewPolyline([]geo.Point{origin, shift(origin, 200, 0)})
	start := time.Unix(0, 0)
	off := shift(origin, 0, 105)
	rules := DefaultRules()
	rules.MinDeviationSeconds = 0
	for _, tc := range []struct {
		name string
		raw  []Sample
		want int
	}{
		{"single raw point", []Sample{{At: start, Position: off}}, 0},
		{"duplicate time", []Sample{{At: start, Position: off}, {At: start, Position: off}}, 0},
		{"two observations", []Sample{{At: start, Position: off}, {At: start.Add(time.Second), Position: off}}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report, err := AnalyzeWithRules(path, nil, nil, tc.raw, rules)
			if err != nil || len(report.Deviations) != tc.want {
				t.Fatalf("report=%+v err=%v", report, err)
			}
		})
	}
	// An observation exactly on the configured distance limit is on route.
	rules.ThresholdM, _ = nearest(path.Points, off)
	report, err := AnalyzeWithRules(path, nil, nil, []Sample{
		{At: start, Position: off}, {At: start.Add(time.Second), Position: off},
	}, rules)
	if err != nil || len(report.Deviations) != 0 {
		t.Fatalf("report=%+v err=%v", report, err)
	}
}

func TestConfigurableStopRules(t *testing.T) {
	first := geo.Point{Lat: 61.25, Lon: 73.35}
	missing, last := shift(first, 100, 0), shift(first, 200, 0)
	start := time.Unix(0, 0)
	path := geo.NewPolyline([]geo.Point{first, last})
	checkpoints := []Checkpoint{
		{Position: first, Planned: start.Add(2 * time.Second)},
		{Position: missing, Planned: start.Add(5 * time.Second)},
		{Position: last, Planned: start.Add(7 * time.Second)},
	}
	raw := []Sample{{At: start, Position: first}, {At: start.Add(10 * time.Second), Position: last}}
	rules := DefaultRules()
	rules.EarlySeconds = 2
	rules.LateSeconds = 3
	rules.MinStopFraction = 2.0 / 3
	report, err := AnalyzeWithRules(path, nil, checkpoints, raw, rules)
	if err != nil || !report.Passed || report.Visited != 2 || report.Stops[0].Status != "on_time" ||
		report.Stops[1].Status != "missed" || report.Stops[2].Status != "on_time" {
		t.Fatalf("report at the permitted boundaries: %+v, err=%v", report, err)
	}
	stricter := rules
	stricter.MinStopFraction = math.Nextafter(rules.MinStopFraction, 1)
	report, err = AnalyzeWithRules(path, nil, checkpoints, raw, stricter)
	if err != nil || report.Passed {
		t.Fatalf("report below the required stop fraction: %+v, err=%v", report, err)
	}
	checkpoints[0].Planned = checkpoints[0].Planned.Add(time.Nanosecond)
	checkpoints[2].Planned = checkpoints[2].Planned.Add(-time.Nanosecond)
	report, err = AnalyzeWithRules(path, nil, checkpoints, raw, rules)
	if err != nil || report.Passed || report.Stops[0].Status != "early" || report.Stops[2].Status != "late" {
		t.Fatalf("report outside the permitted times: %+v, err=%v", report, err)
	}
}

func TestValidateRules(t *testing.T) {
	for _, rules := range []Rules{
		{ThresholdM: math.NaN()}, {ThresholdM: math.Inf(1)}, {ThresholdM: -1},
		{MinDeviationSeconds: -1}, {EarlySeconds: -1}, {LateSeconds: -1},
		{MinStopFraction: math.NaN()}, {MinStopFraction: -0.1}, {MinStopFraction: 1.1},
	} {
		if _, err := NewAnalyzer(geo.Polyline{}, nil, nil, rules); err == nil {
			t.Errorf("accepted invalid rules %+v", rules)
		}
	}
	if report, err := AnalyzeWithRules(geo.Polyline{}, nil, nil, nil, Rules{}); err != nil ||
		report.Passed || len(report.Deviations) != 0 || len(report.Gaps) != 0 {
		t.Fatalf("empty analysis: %+v, err=%v", report, err)
	}
}
