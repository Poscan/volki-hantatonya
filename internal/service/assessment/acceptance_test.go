package assessment

import (
	"reflect"
	"testing"
	"time"

	"surgut-transit/internal/service/routes"
	"surgut-transit/pkg/geo"
)

func TestScheduleMatching(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)
	event := func(trip, kind string, seconds int, stop *int) TripEvent {
		at := start.Add(time.Duration(seconds) * time.Second)
		return TripEvent{TripID: trip, Event: Event{Kind: kind, From: at, To: at, StopIndex: stop}}
	}
	firstStop, secondStop := 0, 1
	byStop := event("a", LateArrivalKind, 0, &firstStop)
	byTime := event("a", LateArrivalKind, 61, nil)
	missedStop := event("a", MissedStopKind, 120, &secondStop)
	early := event("a", EarlyArrivalKind, 180, nil)
	wrongStop := event("a", LateArrivalKind, 30, &secondStop)
	wrongTrip := event("b", LateArrivalKind, 30, &firstStop)
	wrongKind := event("a", EarlyArrivalKind, 30, &firstStop)
	tooFar := event("a", LateArrivalKind, 62, nil)
	firstLabel := event("a", LateArrivalKind, 30, &firstStop)
	timeLabel := event("a", LateArrivalKind, 51, &secondStop)
	missingLabel := event("a", MissedStopKind, 210, &secondStop)
	earlyLabel := event("a", EarlyArrivalKind, 190, nil)
	missedLabel := event("a", LateArrivalKind, 250, nil)
	gpsLabel := event("a", "gps_noise", 310, nil)

	result := CompareEvents(
		[]TripEvent{byStop, byTime, missedStop, early, wrongStop, wrongTrip, wrongKind, tooFar, byStop, gpsLabel},
		[]TripEvent{firstLabel, timeLabel, missingLabel, earlyLabel, missedLabel, gpsLabel},
	)
	if !reflect.DeepEqual(result.Matches, []EventMatch{
		{Detected: byStop, Label: firstLabel},
		{Detected: byTime, Label: timeLabel},
		{Detected: missedStop, Label: missingLabel},
		{Detected: early, Label: earlyLabel},
	}) ||
		!reflect.DeepEqual(result.Missed, []TripEvent{missedLabel}) ||
		!reflect.DeepEqual(result.FalsePositives, []TripEvent{wrongStop, wrongTrip, wrongKind, tooFar, byStop}) {
		t.Fatalf("unexpected comparison: %+v", result)
	}
}

func TestScheduleAcceptanceWithIndependentLabels(t *testing.T) {
	t.Parallel()
	a := geo.Point{Lat: 61.25, Lon: 73.35}
	b := geo.Point{Lat: 61.255, Lon: 73.35}
	c := geo.Point{Lat: 61.26, Lon: 73.35}
	path := geo.NewPolyline([]geo.Point{a, b, c})
	start := time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)
	at := func(seconds int) time.Time { return start.Add(time.Duration(seconds) * time.Second) }
	checkpoints := []Checkpoint{
		{Name: "A", Position: a, Planned: at(45)},
		{Name: "B", Position: b, Planned: at(90)},
		{Name: "C", Position: c, Planned: at(240)},
	}
	samples := []Sample{
		{At: at(0), Position: a},
		{At: at(5), Position: a},
		{At: at(165), Position: b},
		{At: at(170), Position: b},
		{At: at(240), Position: c, SpeedKMH: 30},
	}
	first, third := 0, 2
	labels := []Event{
		{Kind: EarlyArrivalKind, From: at(0), To: at(0), StopIndex: &first},
		{Kind: LateArrivalKind, From: at(175), To: at(175)},
		{Kind: MissedStopKind, From: at(240), To: at(240), StopIndex: &third},
	}
	report := Analyze(path, nil, checkpoints, samples, DemoThresholdM)
	result := CompareTrip("fixture", report, samples, labels)
	if len(result.Matches) != 3 || len(result.Missed) != 0 || len(result.FalsePositives) != 0 {
		t.Fatalf("unexpected comparison: %+v", result)
	}
	late := result.Matches[1].Detected
	if late.Kind != LateArrivalKind || !late.From.Equal(at(165)) || report.Stops[1].DeltaSeconds != 75 {
		t.Fatalf("arrival and delay must come from GPS and the plan: %+v, %+v", late, report.Stops[1])
	}
}

func TestGPSArtifactsAreNegativeControls(t *testing.T) {
	t.Parallel()
	a, b := geo.Point{Lat: 61.25, Lon: 73.35}, geo.Point{Lat: 61.26, Lon: 73.35}
	path := geo.NewPolyline([]geo.Point{a, b})
	start := time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)
	at := func(seconds int) time.Time { return start.Add(time.Duration(seconds) * time.Second) }
	off := shift(a, 40, 160)
	for _, tc := range []struct {
		kind    string
		from    int
		to      int
		samples []Sample
	}{
		{"gps_noise", 5, 15, []Sample{
			{At: at(0), Position: a},
			{At: at(5), Position: shift(a, 10, 40)},
			{At: at(10), Position: shift(a, 30, -35)},
			{At: at(15), Position: shift(a, 55, 30)},
			{At: at(20), Position: b},
		}},
		{"gps_spike", 5, 5, []Sample{
			{At: at(0), Position: a},
			{At: at(5), Position: off},
			{At: at(10), Position: b},
		}},
		{"gps_gap", 11, 29, []Sample{
			{At: at(0), Position: a},
			{At: at(5), Position: off},
			{At: at(10), Position: off},
			{At: at(30), Position: off},
			{At: at(35), Position: off},
			{At: at(40), Position: b},
		}},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			t.Parallel()
			report := Analyze(path, nil, nil, tc.samples, DemoThresholdM)
			result := CompareTrip("artifact", report, tc.samples, []Event{
				{Kind: tc.kind, From: at(tc.from), To: at(tc.to)},
			})
			if len(report.Deviations) != 0 || len(result.Matches) != 0 || len(result.Missed) != 0 ||
				len(result.FalsePositives) != 0 {
				t.Fatalf("GPS artifact counted as a deviation: %+v, %+v", report.Deviations, result)
			}
		})
	}
}

func TestPresetIncidentsOnImportedRoutesWithoutGraph(t *testing.T) {
	t.Parallel()
	catalog, err := routes.LoadGeoJSON("../../../configs/routes/surgut-additional-bus-routes.geojson", nil, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(catalog) != 34 {
		t.Fatalf("got %d imported routes", len(catalog))
	}
	start := time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)
	for _, route := range catalog {
		t.Run(route.Number, func(t *testing.T) {
			checkpoints, samples, labels, _ := generateTrip(route, Incidents, start, DemoThresholdM, nil)
			report := Analyze(route.Line, route.SegmentStreet, checkpoints, samples, DemoThresholdM)
			comparison := CompareTrip(route.ID, report, samples, labels)
			if len(report.Deviations) != 0 || len(comparison.Matches) != len(checkpoints) ||
				len(comparison.Missed) != 0 || len(comparison.FalsePositives) != 0 {
				t.Fatalf("route %s: %d deviations, %d matched, %d missed, %d false positives",
					route.Number, len(report.Deviations), len(comparison.Matches), len(comparison.Missed), len(comparison.FalsePositives))
			}
		})
	}
}
