package assessment

import (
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
	At          time.Time    `json:"at"`
	Plans       []TripPlan   `json:"plans,omitempty"`
	Updates     []TripUpdate `json:"updates"`
	Done        bool         `json:"done"`
	RunID       string       `json:"runId"`
	CompletedAt *time.Time   `json:"completedAt,omitempty"`
}

type replayTrip struct {
	plan     TripPlan
	samples  []Sample
	labels   []Event
	tracker  deviationTracker
	consumed int
	final    TripUpdate
}

type LiveDemo struct {
	trips       []replayTrip
	runID       string
	completedAt time.Time
	started     bool
	finished    bool
}

// NewLiveDemo prepares three independent plans on a shared simulation clock.
func NewLiveDemo(routes []*model.Route, start time.Time) *LiveDemo {
	return NewFleetRun(routes, []time.Time{start, start, start})
}

// Advance feeds each newly available observation once. Labels are only read
// when producing the final comparison.
func (d *LiveDemo) Advance(at time.Time) LiveFrame {
	frame := LiveFrame{At: at, Updates: []TripUpdate{}, Done: true, RunID: d.runID}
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
			trip.final = update
			trip.final.Samples = received
		}
		frame.Updates = append(frame.Updates, update)
	}
	d.started = true
	d.finished = frame.Done
	if frame.Done && len(d.trips) != 0 {
		frame.CompletedAt = &d.completedAt
	}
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
