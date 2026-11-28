package assessment

import (
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"time"

	"surgut-transit/internal/model"
	"surgut-transit/internal/roadnet"
	"surgut-transit/pkg/geo"
)

const (
	ScenarioCustom  = "custom"
	EventDelay      = "delay"
	EventEarly      = "early"
	EventTraffic    = "traffic"
	EventGPSNoise   = "gps_noise"
	EventGPSSpike   = "gps_spike"
	EventGPSGap     = "gps_gap"
	EventDeviation  = deviationKind
	EventReturn     = "return"
	MaxScenarioTime = 24 * time.Hour
)

// ScenarioEvent is a request to alter a trip. At and Duration refer to the
// unmodified schedule. Delay uses Duration as the added wait. Early and
// traffic use a speed multiplier. GPS noise, spikes and deviations use meters.
type ScenarioEvent struct {
	TripID    string
	Kind      string
	At        time.Duration
	Duration  time.Duration
	Intensity float64
}

type ScenarioConfig struct {
	TripID    string
	VehicleID string
	PlannedAt time.Time
	Seed      uint64
	Events    []ScenarioEvent
}

type ScenarioTrip struct {
	TripPlan
	Telemetry []Sample    `json:"telemetry"`
	Injected  []TripEvent `json:"injected"`
	Report    Report      `json:"report"`
}

type generatedScenario struct {
	ScenarioTrip
	expectedStops []Event
}

func scenarioReferenceSchedule() ScheduleTolerances {
	return ScheduleTolerances{EarlySeconds: 30, LateSeconds: 60}
}

// ErrNoDetour means a requested excursion cannot be generated on the road graph.
var ErrNoDetour = errors.New("не удалось построить объезд по дорожному графу")

type scheduledEvent struct {
	ScenarioEvent
	first, end int
}

func (e scheduledEvent) motion() bool {
	switch e.Kind {
	case EventDelay, EventEarly, EventTraffic, EventDeviation:
		return true
	default:
		return false
	}
}

// GenerateScenario uses the same schedule and detector as the single-trip demo.
// An identical route, graph and configuration produce identical observations
// and labels. The detector receives only the resulting telemetry.
func GenerateScenario(route *model.Route, graph *roadnet.Graph, cfg ScenarioConfig, threshold float64) (ScenarioTrip, error) {
	if !(threshold >= 25 && threshold <= 250) {
		return ScenarioTrip{}, errors.New("порог должен быть от 25 до 250 м")
	}
	trip, err := generateScenario(route, graph, cfg, threshold)
	if err != nil {
		return ScenarioTrip{}, err
	}
	trip.Report = Analyze(route.Line, route.SegmentStreet, trip.Checkpoints, trip.Telemetry, threshold)
	return trip.ScenarioTrip, nil
}

func generateScenario(route *model.Route, graph *roadnet.Graph, cfg ScenarioConfig, detourThreshold float64) (generatedScenario, error) {
	if route == nil || !(route.Length() > 0) {
		return generatedScenario{}, errors.New("нужен маршрут с ненулевой длиной")
	}
	if strings.TrimSpace(cfg.TripID) == "" || cfg.PlannedAt.IsZero() {
		return generatedScenario{}, errors.New("нужны tripId и plannedAt")
	}
	checkpoints, baseline, _ := generateTrip(route, Normal, cfg.PlannedAt)
	events, err := scheduleEvents(cfg, len(baseline), detourThreshold)
	if err != nil {
		return generatedScenario{}, err
	}
	vehicleID := cfg.VehicleID
	if vehicleID == "" {
		vehicleID = "demo-01"
	}
	result := generatedScenario{ScenarioTrip: ScenarioTrip{
		TripPlan: TripPlan{
			ID: cfg.TripID, VehicleID: vehicleID, RouteID: route.ID, RouteNumber: route.Number,
			PlannedAt: cfg.PlannedAt, Scenario: ScenarioCustom, Path: route.Line.Points, Checkpoints: checkpoints,
		},
		Telemetry: make([]Sample, 0, len(baseline)),
		Injected:  make([]TripEvent, 0, len(events)),
	}}
	label := func(kind string, from, to time.Time) {
		result.Injected = append(result.Injected, TripEvent{
			TripID: cfg.TripID, Event: Event{Kind: kind, From: from, To: to},
		})
	}

	// Motion is applied first so all labels use the resulting observation clock,
	// while GPS events continue to select observations on the planned clock.
	samples := slices.Clone(baseline)
	before, after := make(map[int][]Sample), make(map[int][]Sample)
	bypassed := make([]bool, len(samples))
	var offset time.Duration
	cursor := 0
	for _, e := range events {
		if !e.motion() {
			continue
		}
		for ; cursor < e.first; cursor++ {
			samples[cursor].At = baseline[cursor].At.Add(offset)
		}
		from := baseline[e.first].At.Add(offset)
		switch e.Kind {
		case EventDelay:
			if e.first > 0 {
				hold := samples[e.first]
				hold.SpeedKMH = 0
				for elapsed := time.Duration(0); elapsed < e.Duration; elapsed += SampleInterval {
					hold.At = from.Add(elapsed)
					before[e.first] = append(before[e.first], hold)
				}
			}
			offset += e.Duration
			label(e.Kind, from, from.Add(e.Duration))
		case EventEarly, EventTraffic:
			planned := baseline[e.end].At.Sub(baseline[e.first].At)
			changed := time.Duration(float64(planned) / e.Intensity)
			for i := e.first; i < e.end; i++ {
				elapsed := baseline[i].At.Sub(baseline[e.first].At)
				samples[i].At = from.Add(time.Duration(float64(elapsed) / e.Intensity))
				samples[i].SpeedKMH *= e.Intensity
				nextElapsed := baseline[i+1].At.Sub(baseline[e.first].At)
				next := from.Add(time.Duration(float64(nextElapsed) / e.Intensity))
				// Slow traffic still emits GPS observations within each changing interval.
				for at := samples[i].At.Add(SampleInterval); at.Before(next); at = at.Add(SampleInterval) {
					fraction := float64(at.Sub(samples[i].At)) / float64(next.Sub(samples[i].At))
					sample := samples[i]
					sample.At = at
					sample.Position = geo.Lerp(sample.Position, baseline[i+1].Position, fraction)
					sample.SpeedKMH += fraction * (baseline[i+1].SpeedKMH*e.Intensity - sample.SpeedKMH)
					after[i] = append(after[i], sample)
				}
			}
			offset += changed - planned
			cursor = e.end
			label(e.Kind, from, from.Add(changed))
		case EventDeviation:
			if err := applyDetour(graph, route.Line, samples[e.first:e.end+1], e.Intensity); err != nil {
				return generatedScenario{}, fmt.Errorf("%s на %s: %w", e.Kind, e.At, err)
			}
			for i := e.first + 1; i < e.end; i++ {
				bypassed[i] = true
			}
			to := baseline[e.end].At.Add(offset)
			label(e.Kind, from, to)
			label(EventReturn, to, to)
		}
	}

	for ; cursor < len(samples); cursor++ {
		samples[cursor].At = baseline[cursor].At.Add(offset)
	}

	random := rand.New(rand.NewPCG(cfg.Seed, cfg.Seed^0x9e3779b97f4a7c15))
	distort := func(sample *Sample, kind string, intensity float64) {
		angle := 2 * math.Pi * random.Float64()
		meters := intensity
		if kind == EventGPSNoise {
			meters *= math.Sqrt(random.Float64())
		}
		sample.Position = shift(sample.Position, meters*math.Cos(angle), meters*math.Sin(angle))
	}
	slotStart := func(i int) time.Time {
		if len(before[i]) > 0 {
			return before[i][0].At
		}
		return samples[i].At
	}
	// Evaluate the planned service time after applying motion, before any GPS
	// corruption, using fixed tolerances independent of the detector rules.
	reference := scenarioReferenceSchedule()
	for i, stop := range checkpoints {
		slot := int(stop.Planned.Sub(cfg.PlannedAt) / SampleInterval)
		arrival := slotStart(slot)
		delta := arrival.Sub(stop.Planned)
		var kind string
		switch {
		case bypassed[slot]:
			kind, arrival = MissedStopKind, stop.Planned
		case delta < -time.Duration(reference.EarlySeconds)*time.Second:
			kind = EarlyArrivalKind
		case delta > time.Duration(reference.LateSeconds)*time.Second:
			kind = LateArrivalKind
		default:
			continue
		}
		result.expectedStops = append(result.expectedStops, Event{Kind: kind, From: arrival, To: arrival, StopIndex: &i})
	}

	missing := make([]bool, len(samples))
	for _, e := range events {
		if e.motion() {
			continue
		}
		from, to := slotStart(e.first), slotStart(e.end)
		switch e.Kind {
		case EventGPSGap:
			for i := e.first; i < e.end; i++ {
				missing[i] = true
			}
		case EventGPSSpike:
			distort(&samples[e.first], e.Kind, e.Intensity)
			from, to = samples[e.first].At, samples[e.first].At
		case EventGPSNoise:
			for i := e.first; i < e.end; i++ {
				for j := range before[i] {
					distort(&before[i][j], e.Kind, e.Intensity)
				}
				distort(&samples[i], e.Kind, e.Intensity)
				for j := range after[i] {
					distort(&after[i][j], e.Kind, e.Intensity)
				}
			}
		}
		label(e.Kind, from, to)
	}
	for i, sample := range samples {
		if missing[i] {
			continue
		}
		result.Telemetry = append(result.Telemetry, before[i]...)
		result.Telemetry = append(result.Telemetry, sample)
		result.Telemetry = append(result.Telemetry, after[i]...)
	}
	slices.SortStableFunc(result.Injected, func(a, b TripEvent) int { return a.From.Compare(b.From) })

	return result, nil
}

func scheduleEvents(cfg ScenarioConfig, count int, threshold float64) ([]scheduledEvent, error) {
	events := make([]scheduledEvent, 0, len(cfg.Events))
	for _, e := range cfg.Events {
		if e.TripID != "" && e.TripID != cfg.TripID {
			return nil, fmt.Errorf("%s: событие относится к другому рейсу %q", e.Kind, e.TripID)
		}
		scheduled, err := scheduleEvent(e, count, threshold)
		if err != nil {
			return nil, fmt.Errorf("%s на %s: %w", e.Kind, e.At, err)
		}
		events = append(events, scheduled)
	}
	slices.SortStableFunc(events, func(a, b scheduledEvent) int { return a.first - b.first })
	previousEnd, previousStart := -1, -1
	for _, e := range events {
		if e.motion() {
			if e.first < previousEnd || e.first == previousStart {
				return nil, errors.New("события движения перекрываются")
			}
			previousStart, previousEnd = e.first, e.end
		}
	}
	return events, nil
}

func scheduleEvent(e ScenarioEvent, count int, threshold float64) (scheduledEvent, error) {
	if e.At < 0 || e.At > MaxScenarioTime || e.At%SampleInterval != 0 ||
		e.Duration < 0 || e.Duration > MaxScenarioTime || e.Duration%SampleInterval != 0 {
		return scheduledEvent{}, fmt.Errorf("момент и длительность должны быть кратны %s и в пределах суток", SampleInterval)
	}
	first, end := int(e.At/SampleInterval), int((e.At+e.Duration)/SampleInterval)
	if e.Kind == EventDelay {
		end = first
	}
	if end >= count {
		return scheduledEvent{}, errors.New("интервал выходит за план рейса")
	}
	if (e.Kind == EventGPSSpike) != (e.Duration == 0) {
		return scheduledEvent{}, errors.New("нулевая длительность допустима только для одиночного выброса")
	}

	var defaultIntensity, minIntensity, maxIntensity float64
	switch e.Kind {
	case EventDelay, EventGPSGap:
		if e.Intensity != 0 {
			return scheduledEvent{}, errors.New("интенсивность для этого вида события не применяется")
		}
	case EventEarly:
		defaultIntensity, minIntensity, maxIntensity = 2, 1.01, 4
	case EventTraffic:
		defaultIntensity, minIntensity, maxIntensity = 0.5, 0.1, 0.99
	case EventGPSNoise:
		defaultIntensity, minIntensity, maxIntensity = 20, 1, 1000
	case EventGPSSpike:
		defaultIntensity, minIntensity, maxIntensity = 400, 1, 1000
	case EventDeviation:
		defaultIntensity, minIntensity, maxIntensity = threshold+25, 1, 1000
		if e.Duration < 2*SampleInterval {
			return scheduledEvent{}, errors.New("для объезда нужны хотя бы три отсчёта, включая выезд и возврат")
		}
	default:
		return scheduledEvent{}, errors.New("неизвестный вид события")
	}
	if e.Intensity == 0 {
		e.Intensity = defaultIntensity
	}
	if !(e.Intensity >= minIntensity && e.Intensity <= maxIntensity) {
		return scheduledEvent{}, fmt.Errorf("интенсивность должна быть от %g до %g", minIntensity, maxIntensity)
	}
	return scheduledEvent{ScenarioEvent: e, first: first, end: end}, nil
}
