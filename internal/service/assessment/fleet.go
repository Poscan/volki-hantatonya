package assessment

import (
	"crypto/rand"
	"fmt"
	"time"

	"surgut-transit/internal/model"
)

const MaxFleetBuses = 100

// FleetResult is the complete output of a finished run. Trips contain all GPS
// samples in stream order, so the final report indexes address these samples.
type FleetResult struct {
	RunID       string       `json:"runId"`
	CompletedAt time.Time    `json:"completedAt"`
	Plans       []TripPlan   `json:"plans"`
	Trips       []TripUpdate `json:"trips"`
}

// NewFleetRun assigns one trip per departure, cycling through the given routes
// in order. Every third bus, starting with the second, receives incidents.
func NewFleetRun(routes []*model.Route, departures []time.Time) *LiveDemo {
	run := &LiveDemo{runID: "run-" + rand.Text(), trips: make([]replayTrip, 0, len(departures))}
	if len(routes) == 0 {
		return run
	}
	for i, departure := range departures {
		route := routes[i%len(routes)]
		scenario := Normal
		if i%3 == 1 {
			scenario = Incidents
		}
		checkpoints, samples, labels := generateTrip(route, scenario, departure)
		plan := TripPlan{
			ID:          fmt.Sprintf("%s-trip-%03d", run.runID, i+1),
			VehicleID:   fmt.Sprintf("%s-bus-%03d", run.runID, i+1),
			RouteID:     route.ID,
			RouteNumber: route.Number,
			Scenario:    scenario,
			PlannedAt:   departure,
			Path:        route.Line.Points,
			Checkpoints: checkpoints,
		}
		run.trips = append(run.trips, replayTrip{
			plan: plan, samples: samples, labels: labels,
			analyzer: newAnalyzer(route.Line, route.SegmentStreet, checkpoints, DefaultRules()),
		})
		last := samples[len(samples)-1].At
		if last.After(run.completedAt) {
			run.completedAt = last
		}
	}
	return run
}

// Result is available after Advance emits Done. The returned data is read-only.
func (d *LiveDemo) Result() (FleetResult, bool) {
	if !d.finished || len(d.trips) == 0 {
		return FleetResult{}, false
	}
	result := FleetResult{
		RunID: d.runID, CompletedAt: d.completedAt,
		Plans: make([]TripPlan, 0, len(d.trips)),
		Trips: make([]TripUpdate, 0, len(d.trips)),
	}
	for _, trip := range d.trips {
		result.Plans = append(result.Plans, trip.plan)
		result.Trips = append(result.Trips, trip.final)
	}
	return result, true
}
