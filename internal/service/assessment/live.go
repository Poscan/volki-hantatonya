package assessment

import (
	"time"

	"surgut-transit/internal/model"
	"surgut-transit/pkg/geo"
)

type TripPlan struct {
	ID          string       `json:"id"`
	VehicleID   string       `json:"vehicleId"`
	RouteID     string       `json:"routeId"`
	RouteNumber string       `json:"routeNumber"`
	Scenario    string       `json:"scenario"`
	PlannedAt   time.Time    `json:"plannedAt"`
	Path        []geo.Point  `json:"path"`
	Checkpoints []Checkpoint `json:"checkpoints"`
	RoadDetours []RoadDetour `json:"roadDetours,omitempty"`
}

type TripUpdate struct {
	ID             string      `json:"id"`
	Status         string      `json:"status"`
	GPSUnavailable bool        `json:"gpsUnavailable"`
	Samples        []Sample    `json:"samples"`
	Report         Report      `json:"report"`
	Injected       []Event     `json:"injected,omitempty"`
	Comparison     *Comparison `json:"comparison,omitempty"`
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
	plan           TripPlan
	samples        []Sample
	labels         []Event
	signalWait     *SignalWait
	analyzer       *Analyzer
	consumed       int
	gpsUnavailable bool
	final          TripUpdate
}

type LiveDemo struct {
	trips          []replayTrip
	runID          string
	reference      *ReferenceLabelRules
	completedAt    time.Time
	gpsTransitions []time.Time
	started        bool
	finished       bool
}

// NewLiveDemo prepares three independent plans on a shared simulation clock.
func NewLiveDemo(routes []*model.Route, start time.Time) *LiveDemo {
	return NewFleetRun(routes, []time.Time{start, start, start}, nil)
}

// Advance feeds each newly available observation once. Labels are only read
// when producing the final comparison.
func (d *LiveDemo) Advance(at time.Time) LiveFrame {
	frame := LiveFrame{At: at, Updates: []TripUpdate{}, Done: true, RunID: d.runID}
	for i := range d.trips {
		trip := &d.trips[i]
		if !d.started {
			frame.Plans = append(frame.Plans, trip.plan)
			for j := 1; j < len(trip.samples); j++ {
				prev, next := trip.samples[j-1].At, trip.samples[j].At
				if next.Sub(prev) > MaxSampleGap {
					d.gpsTransitions = append(d.gpsTransitions, prev.Add(SampleInterval), next)
				}
			}
		}
		first := trip.consumed
		for trip.consumed < len(trip.samples) && !trip.samples[trip.consumed].At.After(at) {
			trip.analyzer.Add(trip.samples[trip.consumed])
			trip.consumed++
		}
		finished := trip.consumed == len(trip.samples)
		frame.Done = frame.Done && finished
		unavailable := false
		if trip.consumed > 0 && !finished {
			prev, next := trip.samples[trip.consumed-1].At, trip.samples[trip.consumed].At
			unavailable = next.Sub(prev) > MaxSampleGap && !at.Before(prev.Add(SampleInterval))
		}
		if d.started && first == trip.consumed && unavailable == trip.gpsUnavailable {
			continue
		}
		trip.gpsUnavailable = unavailable
		status := "waiting"
		if trip.consumed > 0 {
			status = "running"
		}
		received := trip.samples[:trip.consumed]
		report := trip.analyzer.Report(finished)
		update := TripUpdate{ID: trip.plan.ID, Status: status, GPSUnavailable: unavailable, Samples: received[first:], Report: report}
		if finished {
			update.Status = "completed"
			update.Report.SignalWait = trip.signalWait
			update.Injected = trip.labels
			comparison := CompareTrip(trip.plan.ID, report, received, trip.labels)
			comparison.Reference = d.reference
			update.Comparison = &comparison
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
