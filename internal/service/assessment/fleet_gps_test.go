package assessment

import (
	"fmt"
	"reflect"
	"testing"
	"time"

	"surgut-transit/internal/model"
	"surgut-transit/pkg/geo"
)

func TestSeededFleetGPSGaps(t *testing.T) {
	start := time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)
	path := geo.NewPolyline([]geo.Point{
		{Lat: 61.25, Lon: 73.35}, {Lat: 61.25, Lon: 73.39},
		{Lat: 61.27, Lon: 73.39}, {Lat: 61.27, Lon: 73.35}, {Lat: 61.25, Lon: 73.35},
	})
	var routes []*model.Route
	for i := range 6 {
		routes = append(routes, &model.Route{ID: fmt.Sprintf("route-%d", i), Line: path})
	}
	departures := make([]time.Time, 12)
	for i := range departures {
		departures[i] = start.Add(time.Duration(i) * 2 * time.Second)
	}
	newRun := func(seed uint64) *LiveDemo {
		t.Helper()
		run, err := NewScenarioFleetRun(routes, departures, nil, make([][]ScenarioEvent, len(departures)), seed, DefaultRules(), FleetScenarioOptions{})
		if err != nil {
			t.Fatal(err)
		}
		run.AddRandomGPSGaps(seed)
		return run
	}
	gaps := func(run *LiveDemo) map[int]Event {
		result := map[int]Event{}
		selected := map[string]bool{}
		for i, trip := range run.trips {
			for _, event := range trip.labels {
				if event.Kind != EventGPSGap {
					continue
				}
				if selected[trip.plan.RouteID] || event.To.Sub(event.From) < 20*time.Second || event.To.Sub(event.From) > 60*time.Second {
					t.Fatalf("unexpected selected route %s, gap %+v", trip.plan.RouteID, event)
				}
				selected[trip.plan.RouteID] = true
				result[i] = event
			}
		}
		return result
	}

	run := newRun(42)
	want := gaps(run)
	if len(want) != 2 || !reflect.DeepEqual(want, gaps(newRun(42))) || reflect.DeepEqual(want, gaps(newRun(43))) {
		t.Fatalf("seed did not reproduce two outages: %+v", want)
	}
	lost := map[string]Event{}
	seenLost, recovered := map[string]bool{}, map[string]bool{}
	for i, event := range want {
		lost[run.trips[i].plan.ID] = event
	}
	for at, frameCount := start, 0; ; at, frameCount = run.NextFrameAt(at, 200*time.Second), frameCount+1 {
		if frameCount > 30 {
			t.Fatal("fleet clock did not advance")
		}
		frame := run.Advance(at)
		for _, update := range frame.Updates {
			event, selected := lost[update.ID]
			expected := selected && !at.Before(event.From) && at.Before(event.To)
			if update.GPSUnavailable != expected {
				t.Fatalf("trip %s at %s: GPS unavailable = %v, want %v", update.ID, at, update.GPSUnavailable, expected)
			}
			if update.GPSUnavailable {
				seenLost[update.ID] = true
			} else if seenLost[update.ID] && !recovered[update.ID] {
				if !at.Equal(event.To) || len(update.Samples) == 0 || !update.Samples[0].At.Equal(event.To) {
					t.Fatalf("trip %s did not recover on next observation", update.ID)
				}
				recovered[update.ID] = true
			}
			for _, sample := range update.Samples {
				if selected && !sample.At.Before(event.From) && sample.At.Before(event.To) {
					t.Fatalf("trip %s published a missing observation", update.ID)
				}
			}
			if update.Status == "completed" && (!update.Report.Passed || len(update.Report.Deviations) != 0) {
				t.Fatalf("outage wrongly failed trip %s", update.ID)
			}
		}
		if frame.Done {
			break
		}
	}
	if len(seenLost) != 2 || len(recovered) != 2 {
		t.Fatalf("missing loss or recovery frame: %v, %v", seenLost, recovered)
	}
}
