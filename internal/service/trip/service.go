// Package trip — аналитика рейсов симуляции: список рейсов и отчёт по рейсу
// (остановки, сходы с маршрута, скорость и удаление от маршрута по времени).
package trip

import (
	"fmt"
	"time"

	"surgut-transit/internal/algo/assessment"
	"surgut-transit/internal/error/trip/domain"
	tripmodel "surgut-transit/internal/model/trip"
	"surgut-transit/internal/service"
)

const (
	MinThresholdM = 10
	MaxThresholdM = 1000
)

type Config struct {
	ThresholdM float64 `yaml:"threshold_m"`
}

func DefaultConfig() Config {
	return Config{ThresholdM: assessment.DemoThresholdM}
}

func (c Config) Validate() error {
	if !IsValidThreshold(c.ThresholdM) {
		return fmt.Errorf("analytics.threshold_m must be from %d to %d, got %v", MinThresholdM, MaxThresholdM, c.ThresholdM)
	}
	return nil
}

func IsValidThreshold(thresholdM float64) bool {
	return thresholdM >= MinThresholdM && thresholdM <= MaxThresholdM
}

type Service struct {
	sim   service.Simulator
	rules assessment.Rules
}

func NewService(sim service.Simulator, cfg Config) *Service {
	rules := assessment.DefaultRules()
	rules.ThresholdM = cfg.ThresholdM
	return &Service{sim: sim, rules: rules}
}

// List — записанные рейсы.
func (s *Service) List() []tripmodel.Summary {
	return s.sim.Trips()
}

// Analytics — отчёт по рейсу id.
func (s *Service) Analytics(id string, thresholdM float64) (*tripmodel.Analytics, error) {
	trip, ok := s.sim.Trip(id)
	if !ok {
		return nil, domain.NewTripNotFoundError(id)
	}

	report := assessment.AnalyzeSimulationTrip(trip.Route, trip.Checkpoints, trip.Samples, trip.FinishedAt != nil, s.rulesWith(thresholdM))
	at := func(index int) *time.Time {
		if index < 0 || index >= len(trip.Samples) {
			return nil
		}

		return &trip.Samples[index].At
	}

	detail := &tripmodel.Analytics{
		Summary:         trip.Summary,
		FirstObservedAt: at(0),
		LastObservedAt:  at(len(trip.Samples) - 1),
		Telemetry:       make([]tripmodel.TelemetryPoint, 0, len(trip.Samples)),
		GPSOutages:      trip.Outages,
		PlannedEvents:   trip.PlannedEvents,
		PlannedPath:     trip.Route.Line.Points,
		Report:          tripmodel.Assessment{Report: report, Deviations: make([]tripmodel.TimedDeviation, 0, len(report.Deviations))},
	}
	if detail.PlannedEvents == nil {
		detail.PlannedEvents = []tripmodel.PlannedEvent{}
	}
	if !trip.Partial {
		detail.PlannedAt = &trip.StartedAt
	}

	outage := 0
	for i, sample := range trip.Samples {
		point := tripmodel.TelemetryPoint{
			At:        sample.At,
			Position:  sample.Position,
			SpeedKMH:  sample.SpeedKMH,
			DistanceM: assessment.DistanceToRoute(trip.Route.Line.Points, sample.Position),
		}
		for outage < len(trip.Outages) && !trip.Outages[outage].End.After(sample.At) {
			point.GapBefore = point.GapBefore || i > 0 && trip.Outages[outage].Start.After(trip.Samples[i-1].At)
			outage++
		}
		detail.Telemetry = append(detail.Telemetry, point)
	}
	for _, event := range report.Deviations {
		detail.Report.Deviations = append(detail.Report.Deviations, tripmodel.TimedDeviation{
			Deviation: event, StartedAt: at(event.StartIndex), EndedAt: at(event.EndIndex),
		})
	}

	return detail, nil
}

func (s *Service) rulesWith(thresholdM float64) assessment.Rules {
	rules := s.rules
	if thresholdM > 0 {
		rules.ThresholdM = thresholdM
	}
	return rules
}
