package http

import (
	"bufio"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"github.com/rs/zerolog"

	"surgut-transit/internal/model"
	"surgut-transit/internal/repository/runhistory"
	"surgut-transit/internal/roadnet"
	"surgut-transit/internal/service/assessment"
	"surgut-transit/pkg/geo"
	"surgut-transit/pkg/osm"
)

var fleetAcceptanceStart = time.Date(2026, 11, 28, 8, 0, 0, 0, time.FixedZone("Сургут", 5*3600))

type fleetAcceptanceInput struct {
	Kind            string  `json:"kind"`
	AtSeconds       int     `json:"atSeconds"`
	DurationSeconds int     `json:"durationSeconds"`
	Intensity       float64 `json:"intensity,omitempty"`
}

// The oracle is authored with the scenario, in seconds relative to the trip's
// departure. A stop index of -1 means an interval on the road rather than a stop.
type fleetAcceptanceEvent struct {
	kind     string
	stop     int
	from, to int
}

type fleetAcceptanceCase struct {
	name      string
	input     []fleetAcceptanceInput
	passed    bool
	stopDelta int
	events    []fleetAcceptanceEvent
	reference []fleetAcceptanceEvent // When nil, the reference agrees with the expected detections.
}

func fleetAcceptanceCases() []fleetAcceptanceCase {
	// The three fixture stops are at +60, +135 and +275 seconds.
	// For this run the tolerated early/late offsets are 20/40 seconds
	// (inclusive), with two of three visits sufficient for a pass.
	return []fleetAcceptanceCase{
		{name: "clean", passed: true},
		{name: "delay beyond allowance", input: []fleetAcceptanceInput{{Kind: "delay", DurationSeconds: 75}},
			passed: false, stopDelta: 75, events: []fleetAcceptanceEvent{
				{"late_arrival", 0, 135, 135}, {"late_arrival", 1, 210, 210}, {"late_arrival", 2, 350, 350},
			}},
		{name: "delay at allowance", input: []fleetAcceptanceInput{{Kind: "delay", DurationSeconds: 40}}, passed: true, stopDelta: 40},
		{name: "early beyond allowance", input: []fleetAcceptanceInput{{Kind: "early", DurationSeconds: 55, Intensity: 2.75}},
			passed: false, stopDelta: -35, events: []fleetAcceptanceEvent{
				{"early_arrival", 0, 25, 25}, {"early_arrival", 1, 100, 100}, {"early_arrival", 2, 240, 240},
			}},
		{name: "early at allowance", input: []fleetAcceptanceInput{{Kind: "early", DurationSeconds: 40, Intensity: 2}}, passed: true, stopDelta: -20},
		{name: "GPS noise", input: []fleetAcceptanceInput{{Kind: "gps_noise", AtSeconds: 20, DurationSeconds: 15, Intensity: 20}}, passed: true},
		{name: "GPS spike", input: []fleetAcceptanceInput{{Kind: "gps_spike", AtSeconds: 45, Intensity: 400}}, passed: true},
		{name: "GPS gap between stops", input: []fleetAcceptanceInput{{Kind: "gps_gap", AtSeconds: 180, DurationSeconds: 20}}, passed: true},
		{name: "controlled detour bypassing first stop", input: []fleetAcceptanceInput{{Kind: "deviation", DurationSeconds: 135, Intensity: 100}},
			passed: false, events: []fleetAcceptanceEvent{{"deviation", -1, 0, 135}, {"missed_stop", 0, 60, 60}}},
		{name: "traffic", input: []fleetAcceptanceInput{{Kind: "traffic", DurationSeconds: 45, Intensity: 0.375}},
			passed: false, stopDelta: 75, events: []fleetAcceptanceEvent{
				{"late_arrival", 0, 135, 135}, {"late_arrival", 1, 210, 210}, {"late_arrival", 2, 350, 350},
			}},
	}
}

func fleetAcceptanceRoute(t *testing.T) (*model.Route, *roadnet.Graph) {
	t.Helper()
	points := []geo.Point{
		{Lat: 61.25, Lon: 73.35}, {Lat: 61.25, Lon: 73.36}, {Lat: 61.25, Lon: 73.37},
		{Lat: 61.26, Lon: 73.37}, {Lat: 61.26, Lon: 73.35}, {Lat: 61.247, Lon: 73.36},
	}
	data := &osm.Data{Nodes: make(map[int64]osm.Node), Ways: []osm.Way{
		{Nodes: []int64{1, 2, 3, 4, 5, 1}, Tags: map[string]string{"highway": "residential", "oneway": "yes"}},
		{Nodes: []int64{1, 6, 3}, Tags: map[string]string{"highway": "residential", "oneway": "yes"}},
	}}
	for i, p := range points {
		id := int64(i + 1)
		data.Nodes[id] = osm.Node{ID: id, Lat: p.Lat, Lon: p.Lon}
	}
	graph, err := roadnet.Build(data, geo.BBox{})
	if err != nil {
		t.Fatal(err)
	}
	line := geo.NewPolyline(append(points[:5:5], points[0]))
	route := &model.Route{ID: "acceptance-ring", Number: "42", Line: line}
	for i, name := range []string{"A", "B", "C"} {
		route.Stops = append(route.Stops, model.Stop{Name: name, Position: line.Points[i+1], Distance: line.Cum[i+1]})
	}
	return route, graph
}

type fleetAcceptanceRequest struct {
	Count                int       `json:"count"`
	Speed                int       `json:"speed"`
	RouteIDs             []string  `json:"routeIds"`
	StartAt              time.Time `json:"startAt"`
	StartIntervalSeconds int       `json:"startIntervalSeconds"`
	Seed                 int       `json:"seed"`
	Events               []struct {
		fleetAcceptanceInput
		Trips []int `json:"trips"`
	} `json:"events"`
	Rules fleetAcceptanceRules `json:"rules"`
}

type fleetAcceptanceRules struct {
	ThresholdM          int     `json:"thresholdM"`
	MinDeviationSeconds int     `json:"minDeviationSeconds"`
	EarlySeconds        int     `json:"earlySeconds"`
	LateSeconds         int     `json:"lateSeconds"`
	MinStopFraction     float64 `json:"minStopFraction"`
}

type fleetAcceptanceCounts struct {
	matches, missed, falsePositives int
}

func TestConfiguredFleetAcceptance(t *testing.T) {
	route, graph := fleetAcceptanceRoute(t)
	server := fleetAcceptanceServer(t, route, graph)
	cases := fleetAcceptanceCases()
	rules := fleetAcceptanceRules{65, 10, 20, 40, 2.0 / 3}
	const tripCount = 100
	runCases := make([]fleetAcceptanceCase, tripCount)
	for i := range runCases {
		runCases[i] = cases[i%len(cases)]
	}
	run := readFleetAcceptance(t, server, route.ID, runCases, rules)
	checkFleetAcceptance(t, run, runCases, rules)
	checkFleetCSV(t, server, run)

	t.Run("same inputs with relaxed timing rules", func(t *testing.T) {
		// Widening the allowances changes the delay and early-arrival verdicts.
		// The fixed reference still records those six schedule violations.
		relaxedCases := []fleetAcceptanceCase{cases[0], cases[1], cases[3], cases[8]}
		for _, i := range []int{1, 2} {
			test := &relaxedCases[i]
			test.passed, test.reference, test.events = true, test.events, nil
		}
		relaxedRules := fleetAcceptanceRules{65, 10, 35, 75, 2.0 / 3}
		control := readFleetAcceptance(t, server, route.ID, relaxedCases, relaxedRules)
		checkFleetAcceptance(t, control, relaxedCases, relaxedRules)
	})
}

func readFleetAcceptance(t *testing.T, server *httptest.Server, routeID string, cases []fleetAcceptanceCase, rules fleetAcceptanceRules) assessment.Run {
	t.Helper()
	request := fleetAcceptanceRequest{
		Count: len(cases), Speed: 1000, RouteIDs: []string{routeID}, StartAt: fleetAcceptanceStart,
		StartIntervalSeconds: 5, Seed: 42, Rules: rules,
	}
	for i, test := range cases {
		for _, input := range test.input {
			request.Events = append(request.Events, struct {
				fleetAcceptanceInput
				Trips []int `json:"trips"`
			}{input, []int{i + 1}})
		}
	}
	payload, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+"/api/v1/demo/trips/stream", bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	res, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
		message, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		t.Fatalf("expected SSE, got %s (%s): %s", res.Status, res.Header.Get("Content-Type"), message)
	}

	ordered := make([]string, 0, len(cases))
	trips := make(map[string]*assessment.RunTrip, len(cases))
	vehicles := make(map[string]bool, len(cases))
	completed := make(map[string]bool, len(cases))
	var final assessment.LiveFrame
	scanner := bufio.NewScanner(res.Body)
	scanner.Buffer(make([]byte, 64*1024), 32*1024*1024)
	for scanner.Scan() {
		data, ok := strings.CutPrefix(scanner.Text(), "data: ")
		if !ok {
			continue
		}
		if final.Done {
			t.Fatal("SSE emitted another frame after done")
		}
		var frame assessment.LiveFrame
		if err := json.Unmarshal([]byte(data), &frame); err != nil {
			t.Fatal(err)
		}
		if frame.RunID == "" || (final.RunID != "" && frame.RunID != final.RunID) {
			t.Fatalf("unexpected run ID %q, previous %q", frame.RunID, final.RunID)
		}
		if frame.At.Before(final.At) {
			t.Fatal("SSE simulation clock went backwards")
		}
		if (final.RunID == "" && len(frame.Plans) != len(cases)) || (final.RunID != "" && len(frame.Plans) != 0) {
			t.Fatalf("unexpected number of plans in frame: %d", len(frame.Plans))
		}
		for i, plan := range frame.Plans {
			if plan.ID == "" || trips[plan.ID] != nil || plan.VehicleID == "" || vehicles[plan.VehicleID] {
				t.Fatalf("empty or duplicate trip/vehicle ID: %q/%q", plan.ID, plan.VehicleID)
			}
			wantStart := fleetAcceptanceStart.Add(time.Duration(i*5) * time.Second)
			if plan.RouteID != routeID || !plan.PlannedAt.Equal(wantStart) || len(plan.Checkpoints) != 3 {
				t.Fatalf("unexpected plan for trip %d: route=%s, start=%s, stops=%d", i+1, plan.RouteID, plan.PlannedAt, len(plan.Checkpoints))
			}
			for j, offset := range []int{60, 135, 275} {
				if want := wantStart.Add(time.Duration(offset) * time.Second); !plan.Checkpoints[j].Planned.Equal(want) {
					t.Errorf("trip %d stop %d planned at %s, expected %s", i+1, j, plan.Checkpoints[j].Planned, want)
				}
			}
			ordered = append(ordered, plan.ID)
			trips[plan.ID] = &assessment.RunTrip{Plan: plan}
			vehicles[plan.VehicleID] = true
		}
		for _, update := range frame.Updates {
			trip := trips[update.ID]
			if trip == nil || completed[update.ID] {
				t.Fatalf("update for unknown or finished trip %q", update.ID)
			}
			trip.Samples = append(trip.Samples, update.Samples...)
			if update.Status != "completed" {
				if update.Comparison != nil || len(update.Injected) != 0 {
					t.Errorf("comparison or labels before completion of %q", update.ID)
				}
				continue
			}
			completed[update.ID] = true
			trip.Report = update.Report
			trip.Comparison = update.Comparison
			trip.Injected = update.Injected
		}
		final = frame
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if !final.Done || final.CompletedAt == nil || len(completed) != len(cases) {
		t.Fatalf("done=%v, planned=%d, completed=%d, want %d", final.Done, len(ordered), len(completed), len(cases))
	}
	var lastSample time.Time
	for _, trip := range trips {
		for i, sample := range trip.Samples {
			if i > 0 && !sample.At.After(trip.Samples[i-1].At) {
				t.Errorf("trip %q: non-increasing sample times at #%d", trip.Plan.ID, i)
			}
			if sample.At.After(lastSample) {
				lastSample = sample.At
			}
		}
	}
	if !final.CompletedAt.Equal(lastSample) || final.At.Before(lastSample) {
		t.Errorf("terminal SSE frame at %s, completedAt=%s, final sample at %s", final.At, final.CompletedAt, lastSample)
	}

	var archive assessment.Run
	decodeFleetJSON(t, server, final.RunID, &archive)
	if archive.ID != final.RunID || archive.TripCount != len(cases) || len(archive.Trips) != len(cases) ||
		!archive.SimulationStartedAt.Equal(fleetAcceptanceStart) || !archive.SimulationFinishedAt.Equal(final.At) || archive.CompletedAt.IsZero() {
		t.Fatalf("unexpected JSON export summary: %+v; %d trips", archive.RunSummary, len(archive.Trips))
	}
	for i, id := range ordered {
		want, got := trips[id], archive.Trips[i]
		if got.Plan.ID != id || !reflect.DeepEqual(want.Plan, got.Plan) || !reflect.DeepEqual(want.Samples, got.Samples) ||
			!reflect.DeepEqual(want.Report, got.Report) || !slices.EqualFunc(want.Injected, got.Injected, func(a, b assessment.Event) bool { return reflect.DeepEqual(a, b) }) ||
			!reflect.DeepEqual(want.Comparison, got.Comparison) {
			t.Errorf("JSON export differs from SSE for trip %d (%q)", i+1, id)
		}
	}
	return archive
}

func openFleetExport(t *testing.T, server *httptest.Server, runID, format string) io.ReadCloser {
	t.Helper()
	res, err := server.Client().Get(server.URL + "/api/v1/demo/runs/" + runID + "/export?format=" + format)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusOK ||
		!strings.HasPrefix(res.Header.Get("Content-Type"), map[string]string{"csv": "text/csv", "json": "application/json"}[format]) ||
		res.Header.Get("Content-Disposition") != fmt.Sprintf("attachment; filename=\"run-%s.%s\"", runID, format) {
		res.Body.Close()
		t.Fatalf("unexpected %s export response: %s, %v", format, res.Status, res.Header)
	}
	return res.Body
}

func decodeFleetJSON(t *testing.T, server *httptest.Server, runID string, run *assessment.Run) {
	t.Helper()
	body := openFleetExport(t, server, runID, "json")
	defer body.Close()
	if err := json.NewDecoder(body).Decode(run); err != nil {
		t.Fatal(err)
	}
}

func checkFleetCSV(t *testing.T, server *httptest.Server, run assessment.Run) {
	t.Helper()
	body := openFleetExport(t, server, run.ID, "csv")
	defer body.Close()
	reader := csv.NewReader(body)
	header, err := reader.Read()
	if err != nil {
		t.Fatal(err)
	}
	column := make(map[string]int, len(header))
	for i, field := range header {
		column[field] = i
	}
	for _, field := range []string{
		"run_id", "trip_id", "trip_count", "passed", "sample_count",
		"plan_json", "samples_json", "report_json", "injected_json", "comparison_json",
	} {
		if _, ok := column[field]; !ok {
			t.Fatalf("CSV missing column %q", field)
		}
	}
	for _, trip := range run.Trips {
		row, err := reader.Read()
		if err != nil {
			t.Fatalf("CSV trip %s: %v", trip.Plan.ID, err)
		}
		for key, want := range map[string]string{
			"run_id": run.ID, "trip_id": trip.Plan.ID, "trip_count": strconv.Itoa(run.TripCount),
			"passed": strconv.FormatBool(trip.Report.Passed), "sample_count": strconv.Itoa(len(trip.Samples)),
		} {
			if got := row[column[key]]; got != want {
				t.Errorf("trip %s: CSV %s=%q, want %q", trip.Plan.ID, key, got, want)
			}
		}
		for key, value := range map[string]any{
			"plan_json": trip.Plan, "samples_json": trip.Samples, "report_json": trip.Report,
			"injected_json": trip.Injected, "comparison_json": trip.Comparison,
		} {
			want, err := json.Marshal(value)
			if err != nil {
				t.Fatal(err)
			}
			if got := row[column[key]]; got != string(want) {
				t.Errorf("trip %s: CSV %s differs from JSON export", trip.Plan.ID, key)
			}
		}
	}
	if _, err := reader.Read(); err != io.EOF {
		t.Fatalf("expected end of CSV after %d trips, got %v", run.TripCount, err)
	}
}

var fleetAcceptanceKinds = []string{"deviation", "early_arrival", "late_arrival", "missed_stop"}

func checkFleetAcceptance(t *testing.T, run assessment.Run, cases []fleetAcceptanceCase, rules fleetAcceptanceRules) {
	t.Helper()
	totals := make(map[string]fleetAcceptanceCounts)
	comparisons := make(map[string]fleetAcceptanceCounts)
	controlCounts := make(map[string]int)
	wantSchedule := assessment.ScheduleTolerances{EarlySeconds: 30, LateSeconds: 60}
	var passed, wantPassed, verdictDifferences, clean int
	for i, trip := range run.Trips {
		test := cases[i]
		scope := fmt.Sprintf("trip %03d (%s)", i+1, test.name)
		if len(test.input) == 0 {
			clean++
		}
		if test.passed {
			wantPassed++
		}
		if trip.Report.Passed {
			passed++
		}
		if trip.Report.Passed != test.passed {
			verdictDifferences++
			t.Errorf("%s: passed=%v, want %v", scope, trip.Report.Passed, test.passed)
		}
		if trip.Report.ThresholdM != float64(rules.ThresholdM) || trip.Report.MinDeviationSeconds != rules.MinDeviationSeconds ||
			trip.Report.EarlySeconds != rules.EarlySeconds || trip.Report.LateSeconds != rules.LateSeconds ||
			trip.Report.MinStopFraction != rules.MinStopFraction {
			t.Errorf("%s: incorrect rules in report", scope)
		}
		comparison := trip.Comparison
		if comparison == nil || comparison.Reference == nil || comparison.Reference.Schedule == nil ||
			*comparison.Reference.Schedule != wantSchedule || comparison.Reference.PresetLateShiftSeconds != 0 ||
			comparison.ScheduleMatchToleranceSeconds == nil || *comparison.ScheduleMatchToleranceSeconds != 10 {
			t.Errorf("%s: incorrect reference or matching tolerances in comparison: %+v", scope, comparison)
		}
		for _, input := range test.input {
			controlCounts[input.Kind]++
		}
		checkFleetLabels(t, scope, trip, test)
		checkFleetGPSSignal(t, scope, trip, test.input, run.Trips[0])

		got := fleetReportEvents(t, scope, trip, test.stopDelta)
		found := make([]bool, len(test.events))
		for _, event := range got {
			index := slices.IndexFunc(test.events, func(want fleetAcceptanceEvent) bool {
				return fleetEventAgrees(event, want)
			})
			stats := totals[event.kind]
			if index == -1 || found[index] {
				stats.falsePositives++
				t.Errorf("%s: unexpected or duplicate detection %+v", scope, event)
			} else {
				found[index] = true
				stats.matches++
			}
			totals[event.kind] = stats
		}
		for j, want := range test.events {
			if !found[j] {
				stats := totals[want.kind]
				stats.missed++
				totals[want.kind] = stats
				t.Errorf("%s: missed expected event %+v", scope, want)
			}
		}
		checkFleetComparison(t, scope, trip, test, got, comparisons)
	}
	if wantPassed == 0 || wantPassed == len(cases) || passed == 0 || passed == len(cases) {
		t.Errorf("expected passes and failures, got %d passes out of %d", passed, len(cases))
	}
	t.Logf("completed=%d/%d clean=%d configured=%d passed=%d failed=%d verdict_mismatches=%d",
		len(run.Trips), len(cases), clean, len(cases)-clean, passed, len(cases)-passed, verdictDifferences)
	for _, kind := range fleetAcceptanceKinds {
		counts := totals[kind]
		reported := comparisons[kind]
		t.Logf("%s oracle: matches=%d missed=%d false_positives=%d; product comparison: matches=%d missed=%d false_positives=%d",
			kind, counts.matches, counts.missed, counts.falsePositives, reported.matches, reported.missed, reported.falsePositives)
	}
	t.Logf("configured inputs: %v", controlCounts)
}

// Check raw detections independently of the exported comparison and labels.
func fleetReportEvents(t *testing.T, scope string, trip assessment.RunTrip, wantDelta int) []fleetAcceptanceEvent {
	t.Helper()
	var events []fleetAcceptanceEvent
	at := func(instant time.Time) int { return int(instant.Sub(trip.Plan.PlannedAt) / time.Second) }
	for _, d := range trip.Report.Deviations {
		if d.StartIndex < 0 || d.EndIndex < d.StartIndex || d.EndIndex >= len(trip.Samples) {
			t.Errorf("%s: invalid deviation sample range %d..%d", scope, d.StartIndex, d.EndIndex)
			continue
		}
		from, to := at(trip.Samples[d.StartIndex].At), at(trip.Samples[d.EndIndex].At)
		if to-from != d.DurationSeconds || d.MaxDistanceM <= trip.Report.ThresholdM {
			t.Errorf("%s: inconsistent deviation duration or distance: %+v", scope, d)
		}
		events = append(events, fleetAcceptanceEvent{"deviation", -1, from, to})
		checkFleetSegment(t, scope, trip, d)
	}
	if len(trip.Report.Stops) != len(trip.Plan.Checkpoints) {
		t.Errorf("%s: report has %d stops for a %d-stop plan", scope, len(trip.Report.Stops), len(trip.Plan.Checkpoints))
	}
	visited := 0
	for i, stop := range trip.Report.Stops {
		switch stop.Status {
		case "early", "late", "on_time":
			if stop.Actual == nil {
				t.Errorf("%s: stop %d has status %s without an actual arrival", scope, i, stop.Status)
				continue
			}
			visited++
			delta := at(*stop.Actual) - at(stop.Planned)
			if delta != wantDelta || stop.DeltaSeconds != wantDelta {
				t.Errorf("%s: stop %d offset=%d seconds, reported=%d, want %d", scope, i, delta, stop.DeltaSeconds, wantDelta)
			}
			if stop.Status != "on_time" {
				when := at(*stop.Actual)
				events = append(events, fleetAcceptanceEvent{stop.Status + "_arrival", i, when, when})
			}
		case "missed":
			if stop.Actual != nil {
				t.Errorf("%s: missed stop %d has an actual arrival", scope, i)
			}
			when := at(stop.Planned)
			events = append(events, fleetAcceptanceEvent{"missed_stop", i, when, when})
		default:
			t.Errorf("%s: unexpected final stop status %q", scope, stop.Status)
		}
	}
	if trip.Report.Visited != visited {
		t.Errorf("%s: report says %d visits, counted %d from statuses", scope, trip.Report.Visited, visited)
	}
	return events
}

func fleetEventAgrees(event, want fleetAcceptanceEvent) bool {
	if event.kind != want.kind || event.stop != want.stop || event.to < event.from {
		return false
	}
	if event.kind == "deviation" {
		return event.from <= want.to && event.to >= want.from
	}
	return event.from == want.from && event.to == want.to
}

func fleetReference(test fleetAcceptanceCase) []fleetAcceptanceEvent {
	if test.reference != nil {
		return test.reference
	}
	return test.events
}

func checkFleetComparison(t *testing.T, scope string, trip assessment.RunTrip, test fleetAcceptanceCase,
	detected []fleetAcceptanceEvent, totals map[string]fleetAcceptanceCounts,
) {
	t.Helper()
	comparison := trip.Comparison
	if comparison == nil {
		t.Errorf("%s: missing final comparison", scope)
		return
	}
	var pairs, missed []fleetAcceptanceEvent
	for _, label := range fleetReference(test) {
		if slices.Contains(test.events, label) {
			pairs = append(pairs, label)
		} else {
			missed = append(missed, label)
		}
	}
	checkTripEvents := func(bucket string, got []assessment.TripEvent, want []fleetAcceptanceEvent) {
		t.Helper()
		events := make([]fleetAcceptanceEvent, 0, len(got))
		for _, event := range got {
			if event.TripID != trip.Plan.ID {
				t.Errorf("%s: comparison %s event points to trip %q", scope, bucket, event.TripID)
			}
			events = append(events, fleetRelativeEvent(trip.Plan.PlannedAt, event.Event))
		}
		if !slices.Equal(events, want) {
			t.Errorf("%s: comparison %s=%+v, want %+v", scope, bucket, events, want)
		}
	}
	labels := make([]assessment.TripEvent, 0, len(comparison.Matches))
	for _, match := range comparison.Matches {
		label := fleetRelativeEvent(trip.Plan.PlannedAt, match.Label.Event)
		actual := fleetRelativeEvent(trip.Plan.PlannedAt, match.Detected.Event)
		if match.Detected.TripID != trip.Plan.ID || !slices.Contains(detected, actual) || !fleetEventAgrees(actual, label) {
			t.Errorf("%s: invalid comparison pair %+v", scope, match)
		}
		labels = append(labels, match.Label)
		counts := totals[label.kind]
		counts.matches++
		totals[label.kind] = counts
	}
	for _, event := range comparison.Missed {
		counts := totals[event.Kind]
		counts.missed++
		totals[event.Kind] = counts
	}
	for _, event := range comparison.FalsePositives {
		counts := totals[event.Kind]
		counts.falsePositives++
		totals[event.Kind] = counts
	}
	checkTripEvents("matches", labels, pairs)
	checkTripEvents("missed", comparison.Missed, missed)
	checkTripEvents("false positives", comparison.FalsePositives, nil)
}

func fleetRelativeEvent(start time.Time, event assessment.Event) fleetAcceptanceEvent {
	stop := -1
	if event.StopIndex != nil {
		stop = *event.StopIndex
	}
	return fleetAcceptanceEvent{event.Kind, stop, int(event.From.Sub(start) / time.Second), int(event.To.Sub(start) / time.Second)}
}

func checkFleetLabels(t *testing.T, scope string, trip assessment.RunTrip, test fleetAcceptanceCase) {
	t.Helper()
	var scored, operational []fleetAcceptanceEvent
	for _, label := range trip.Injected {
		relative := fleetRelativeEvent(trip.Plan.PlannedAt, label)
		if slices.Contains(fleetAcceptanceKinds, label.Kind) {
			scored = append(scored, relative)
		} else {
			operational = append(operational, relative)
		}
	}
	for _, want := range fleetReference(test) {
		i := slices.Index(scored, want)
		if i < 0 {
			t.Errorf("%s: missing expected label %+v, got %v", scope, want, scored)
		} else {
			scored = slices.Delete(scored, i, i+1)
		}
	}
	if len(scored) != 0 {
		t.Errorf("%s: unexpected scored labels %+v", scope, scored)
	}

	// Verify the input left independent evidence in the archived raw telemetry.
	if len(trip.Samples) < 2 {
		t.Errorf("%s: incomplete track", scope)
		return
	}
	var wantOperational []fleetAcceptanceEvent
	for _, input := range test.input {
		switch input.Kind {
		case "delay":
			wantOperational = append(wantOperational, fleetAcceptanceEvent{"delay", -1, 0, input.DurationSeconds})
			if want := trip.Plan.PlannedAt.Add(time.Duration(input.DurationSeconds) * time.Second); !trip.Samples[0].At.Equal(want) {
				t.Errorf("%s: first observation at %s, want %s", scope, trip.Samples[0].At, want)
			}
		case "early", "traffic":
			wantOperational = append(wantOperational, fleetAcceptanceEvent{input.Kind, -1, 0, int(float64(input.DurationSeconds) / input.Intensity)})
		case "gps_noise", "gps_gap", "gps_spike":
			wantOperational = append(wantOperational, fleetAcceptanceEvent{input.Kind, -1, input.AtSeconds, input.AtSeconds + input.DurationSeconds})
			if input.Kind == "gps_gap" {
				from := trip.Plan.PlannedAt.Add(time.Duration(input.AtSeconds) * time.Second)
				to := from.Add(time.Duration(input.DurationSeconds) * time.Second)
				if slices.ContainsFunc(trip.Samples, func(s assessment.Sample) bool {
					return !s.At.Before(from) && s.At.Before(to)
				}) || !slices.ContainsFunc(trip.Report.Gaps, func(gap assessment.Gap) bool {
					return gap.From.Equal(from.Add(-5*time.Second)) && gap.To.Equal(to)
				}) {
					t.Errorf("%s: gap is missing from the track or report", scope)
				}
			}
		case "deviation":
			wantOperational = append(wantOperational, fleetAcceptanceEvent{"return", -1, input.DurationSeconds, input.DurationSeconds})
			checkFleetDetour(t, scope, trip, input.DurationSeconds)
		}
	}
	if !slices.Equal(operational, wantOperational) {
		t.Errorf("%s: operational labels %+v, want %+v", scope, operational, wantOperational)
	}
}

func checkFleetDetour(t *testing.T, scope string, trip assessment.RunTrip, duration int) {
	t.Helper()
	if len(trip.Plan.Path) < 3 {
		t.Errorf("%s: missing planned path", scope)
		return
	}
	departure, rejoin := trip.Plan.Path[0], trip.Plan.Path[2]
	via := geo.Point{Lat: 61.247, Lon: 73.36}
	wantReturn := trip.Plan.PlannedAt.Add(time.Duration(duration) * time.Second)
	var reachedVia, returned bool
	onEdge := func(a, p, b geo.Point) bool {
		return geo.Distance(a, p)+geo.Distance(p, b)-geo.Distance(a, b) < 0.05
	}
	for _, sample := range trip.Samples {
		if sample.At.After(wantReturn) {
			break
		}
		p := sample.Position
		if !onEdge(departure, p, via) && !onEdge(via, p, rejoin) {
			t.Errorf("%s: detour sample outside the two connecting roads: %+v", scope, sample)
		}
		reachedVia = reachedVia || geo.Distance(p, via) <= 1
		returned = returned || sample.At.Equal(wantReturn) && geo.Distance(p, rejoin) <= 1
	}
	if !reachedVia || !returned {
		t.Errorf("%s: bypass vertex reached=%v, returned to the plan=%v", scope, reachedVia, returned)
	}
}

func fleetAcceptanceServer(t *testing.T, route *model.Route, graph *roadnet.Graph) *httptest.Server {
	t.Helper()
	store, err := runhistory.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	log := zerolog.Nop()
	mux := runtime.NewServeMux()
	demo := NewDemo(acceptanceRoutes{route: route}, store, &log, graph)
	if err := demo.RegisterGateway(context.Background(), mux, "", nil); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

func checkFleetSegment(t *testing.T, scope string, trip assessment.RunTrip, d assessment.Deviation) {
	t.Helper()
	if d.Street != "" {
		t.Errorf("%s: unnamed route unexpectedly has street %q", scope, d.Street)
	}
	path := geo.NewPolyline(trip.Plan.Path)
	for _, projection := range []*assessment.PlannedRoutePosition{d.PlannedStart, d.PlannedEnd, d.PlannedPeak} {
		if projection == nil || projection.SegmentIndex < 0 || projection.SegmentIndex >= len(path.Points)-1 ||
			projection.SampleIndex < d.StartIndex || projection.SampleIndex > d.EndIndex {
			t.Errorf("%s: invalid projected section of the unnamed route: %+v", scope, projection)
			return
		}
		i := projection.SegmentIndex
		if !(projection.DistanceM >= path.Cum[i]-0.01 && projection.DistanceM <= path.Cum[i+1]+0.01) {
			t.Errorf("%s: projected distance outside segment: %+v", scope, projection)
		}
		p, _ := path.At(projection.DistanceM)
		if !(geo.Distance(p, projection.Position) < 1) {
			t.Errorf("%s: projection is outside the planned line: %+v", scope, projection)
		}
	}
	if d.PlannedStart.SampleIndex != d.StartIndex || d.PlannedEnd.SampleIndex != d.EndIndex ||
		d.PlannedStart.DistanceM == d.PlannedEnd.DistanceM {
		t.Errorf("%s: projected endpoints do not identify a section of the plan: %+v", scope, d)
	}
}

func checkFleetGPSSignal(t *testing.T, scope string, trip assessment.RunTrip, inputs []fleetAcceptanceInput, clean assessment.RunTrip) {
	t.Helper()
	for _, input := range inputs {
		if input.Kind != "gps_noise" && input.Kind != "gps_spike" {
			continue
		}
		first := time.Duration(input.AtSeconds) * time.Second
		last := first + time.Duration(input.DurationSeconds)*time.Second
		maxShift := 0.0
		for i, sample := range trip.Samples {
			offset := sample.At.Sub(trip.Plan.PlannedAt)
			if offset < first || offset > last {
				continue
			}
			if i >= len(clean.Samples) || clean.Samples[i].At.Sub(clean.Plan.PlannedAt) != offset {
				t.Errorf("%s: GPS noise or spike changed observation cadence", scope)
				return
			}
			maxShift = max(maxShift, geo.Distance(sample.Position, clean.Samples[i].Position))
		}
		if !(maxShift > 1 && maxShift < input.Intensity+1) ||
			(input.Kind == "gps_spike" && maxShift < input.Intensity-1) {
			t.Errorf("%s: GPS control shifted raw observations by %.2f m, configured %.0f m", scope, maxShift, input.Intensity)
		}
	}
}
