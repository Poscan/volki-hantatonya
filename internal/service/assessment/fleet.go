package assessment

import (
	"crypto/rand"
	"fmt"
	"slices"
	"time"

	"surgut-transit/internal/model"
	"surgut-transit/internal/roadnet"
	"surgut-transit/internal/service/routes"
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
func NewFleetRun(routes []*model.Route, departures []time.Time, graph *roadnet.Graph) *LiveDemo {
	run := &LiveDemo{
		runID: rand.Text(), trips: make([]replayTrip, 0, len(departures)),
		reference: &ReferenceLabelRules{PresetLateShiftSeconds: int(demoDelay / time.Second)},
	}
	if len(routes) == 0 {
		return run
	}
	for i, departure := range departures {
		route := routes[i%len(routes)]
		scenario := Normal
		if i%3 == 1 {
			scenario = Incidents
		}
		checkpoints, samples, labels, roadDetours := generateTrip(route, scenario, departure, DemoThresholdM, graph)
		plan := TripPlan{
			ID:          run.tripID(i),
			VehicleID:   run.vehicleID(i),
			RouteID:     route.ID,
			RouteNumber: route.Number,
			Scenario:    scenario,
			PlannedAt:   departure,
			Path:        route.Line.Points,
			Checkpoints: checkpoints,
			RoadDetours: roadDetours,
		}
		run.addTrip(route, plan, samples, labels, DefaultRules(), nil)
	}
	return run
}

type FleetScenarioOptions struct {
	TrafficSignals bool
	SignalMatcher  *routes.SignalMatcher
}

// NewScenarioFleetRun prepares all trips before playback. Events are indexed
// in departure-list order, as are the emitted plans.
func NewScenarioFleetRun(routes []*model.Route, departures []time.Time, graph *roadnet.Graph, events [][]ScenarioEvent, seed uint64, rules Rules, options FleetScenarioOptions) (*LiveDemo, error) {
	if err := rules.Validate(); err != nil {
		return nil, fmt.Errorf("некорректные правила зачёта: %w", err)
	}
	if len(routes) == 0 || len(departures) == 0 || len(events) != len(departures) {
		return nil, fmt.Errorf("нужны маршруты и список событий для каждого рейса")
	}
	schedule := scenarioReferenceSchedule()
	run := &LiveDemo{
		runID: rand.Text(), trips: make([]replayTrip, 0, len(departures)),
		reference: &ReferenceLabelRules{Schedule: &schedule},
	}
	for i, departure := range departures {
		route := routes[i%len(routes)]
		cfg := ScenarioConfig{
			TripID: run.tripID(i), VehicleID: run.vehicleID(i),
			PlannedAt: departure, Seed: seed + uint64(i), Events: events[i],
		}
		// Keep the default physical excursion independent of the detector rules.
		trip, err := generateScenario(route, graph, cfg, DemoThresholdM, options)
		if err != nil {
			return nil, fmt.Errorf("рейс %d, маршрут %s: %w", i+1, route.ID, err)
		}
		labels := make([]Event, 0, len(trip.Injected)+len(trip.expectedStops))
		for _, label := range trip.Injected {
			labels = append(labels, label.Event)
		}
		labels = append(labels, trip.expectedStops...)
		slices.SortStableFunc(labels, func(a, b Event) int { return a.From.Compare(b.From) })
		run.addTrip(route, trip.TripPlan, trip.Telemetry, labels, rules, trip.signalWait)
		if options.TrafficSignals {
			run.trips[i].analyzer.isSignal = knownSignalPosition(route, options.SignalMatcher)
		}
	}
	return run, nil
}

func (d *LiveDemo) tripID(i int) string {
	return fmt.Sprintf("%s-trip-%03d", d.runID, i+1)
}

func (d *LiveDemo) vehicleID(i int) string {
	return fmt.Sprintf("%s-bus-%03d", d.runID, i+1)
}

func (d *LiveDemo) addTrip(route *model.Route, plan TripPlan, samples []Sample, labels []Event, rules Rules, signalWait *SignalWait) {
	d.trips = append(d.trips, replayTrip{
		plan: plan, samples: samples, labels: labels, signalWait: signalWait,
		analyzer: newAnalyzer(route.Line, route.SegmentStreet, plan.Checkpoints, rules),
	})
	last := samples[len(samples)-1].At
	if len(d.trips) == 1 || last.After(d.completedAt) {
		d.completedAt = last
	}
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
