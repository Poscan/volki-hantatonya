package assessment

import (
	"fmt"
	"time"

	"surgut-transit/internal/model"
	"surgut-transit/pkg/geo"
)

const DemoThresholdM = 65

type TripPlan struct {
	ID          string       `json:"id"`
	VehicleID   string       `json:"vehicleId"`
	RouteID     string       `json:"routeId"`
	RouteNumber string       `json:"routeNumber"`
	Scenario    string       `json:"scenario"`
	PlannedAt   time.Time    `json:"plannedAt"`
	Path        []geo.Point  `json:"path"`
	Checkpoints []Checkpoint `json:"checkpoints"`
}

type TripUpdate struct {
	ID         string      `json:"id"`
	Status     string      `json:"status"`
	Samples    []Sample    `json:"samples"`
	Report     Report      `json:"report"`
	Injected   []Event     `json:"injected,omitempty"`
	Comparison *Comparison `json:"comparison,omitempty"`
}

type LiveFrame struct {
	At      time.Time    `json:"at"`
	Plans   []TripPlan   `json:"plans,omitempty"`
	Updates []TripUpdate `json:"updates"`
	Done    bool         `json:"done"`
}

type replayTrip struct {
	plan     TripPlan
	samples  []Sample
	labels   []Event
	tracker  deviationTracker
	consumed int
}

type LiveDemo struct {
	trips   []replayTrip
	started bool
}

// NewLiveDemo prepares three independent plans on a shared simulation clock.
// When fewer than three routes are available, several buses share a route.
func NewLiveDemo(routes []*model.Route, start time.Time) *LiveDemo {
	demo := &LiveDemo{}
	if len(routes) == 0 {
		return demo
	}
	for i, scenario := range []string{Normal, Incidents, Normal} {
		route := routes[i%len(routes)]
		checkpoints, samples, labels := generateTrip(route, scenario, start)
		plan := TripPlan{
			ID:          fmt.Sprintf("%s-live-%02d", route.ID, i+1),
			VehicleID:   fmt.Sprintf("live-bus-%02d", i+1),
			RouteID:     route.ID,
			RouteNumber: route.Number,
			Scenario:    scenario,
			PlannedAt:   start,
			Path:        route.Line.Points,
			Checkpoints: checkpoints,
		}
		demo.trips = append(demo.trips, replayTrip{
			plan: plan, samples: samples, labels: labels,
			tracker: newDeviationTracker(route.Line, route.SegmentStreet, DemoThresholdM),
		})
	}
	return demo
}

// Advance feeds each newly available observation once. Labels are only read
// when producing the final comparison.
func (d *LiveDemo) Advance(at time.Time) LiveFrame {
	frame := LiveFrame{At: at, Updates: []TripUpdate{}, Done: true}
	for i := range d.trips {
		trip := &d.trips[i]
		if !d.started {
			frame.Plans = append(frame.Plans, trip.plan)
		}
		first := trip.consumed
		for trip.consumed < len(trip.samples) && !trip.samples[trip.consumed].At.After(at) {
			trip.tracker.add(trip.samples[trip.consumed])
			trip.consumed++
		}
		finished := trip.consumed == len(trip.samples)
		frame.Done = frame.Done && finished
		if d.started && first == trip.consumed {
			continue
		}
		status := "waiting"
		if trip.consumed > 0 {
			status = "running"
		}
		received := trip.samples[:trip.consumed]
		report := buildReport(trip.plan.Checkpoints, received, trip.tracker.deviations(), DemoThresholdM, finished)
		update := TripUpdate{ID: trip.plan.ID, Status: status, Samples: received[first:], Report: report}
		if finished {
			update.Status = "completed"
			update.Injected = trip.labels
			update.Comparison = trip.compare(report.Deviations, received)
		}
		frame.Updates = append(frame.Updates, update)
	}
	d.started = true
	return frame
}

func (t *replayTrip) compare(deviations []Deviation, samples []Sample) *Comparison {
	detected := make([]TripEvent, 0, len(deviations))
	for _, event := range deviations {
		detected = append(detected, TripEvent{TripID: t.plan.ID, Event: Event{
			Kind: deviationKind, From: samples[event.StartIndex].At, To: samples[event.EndIndex].At,
		}})
	}
	labels := make([]TripEvent, 0, len(t.labels))
	for _, label := range t.labels {
		labels = append(labels, TripEvent{TripID: t.plan.ID, Event: label})
	}
	comparison := compareDeviations(detected, labels)
	return &comparison
}
