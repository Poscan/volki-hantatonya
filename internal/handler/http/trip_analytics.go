package http

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"google.golang.org/grpc"

	"surgut-transit/internal/service/assessment"
	"surgut-transit/internal/service/simulator"
)

type SimulationAnalytics struct {
	sim *simulator.Simulator
}

func NewSimulationAnalytics(sim *simulator.Simulator) *SimulationAnalytics {
	return &SimulationAnalytics{sim: sim}
}

func (a *SimulationAnalytics) Register(*grpc.Server) {}

func (a *SimulationAnalytics) RegisterGateway(_ context.Context, mux *runtime.ServeMux, _ string, _ []grpc.DialOption) error {
	const trips = "/api/v1/simulation/trips"
	if err := mux.HandlePath(http.MethodGet, trips, a.list); err != nil {
		return err
	}
	return mux.HandlePath(http.MethodGet, trips+"/{trip_id}", a.get)
}

type timedDeviation struct {
	assessment.Deviation
	StartedAt *time.Time `json:"startedAt,omitempty"`
	EndedAt   *time.Time `json:"endedAt,omitempty"`
}

type tripAssessment struct {
	assessment.Report
	Deviations []timedDeviation `json:"deviations"`
}

type telemetryPoint struct {
	At        time.Time `json:"at"`
	SpeedKMH  float64   `json:"speedKmh"`
	DistanceM float64   `json:"distanceM"`
	GapBefore bool      `json:"gapBefore,omitempty"`
}

type simulationTripAnalytics struct {
	simulator.TripSummary
	PlannedAt       *time.Time            `json:"plannedAt,omitempty"`
	FirstObservedAt *time.Time            `json:"firstObservedAt,omitempty"`
	LastObservedAt  *time.Time            `json:"lastObservedAt,omitempty"`
	Report          tripAssessment        `json:"report"`
	Telemetry       []telemetryPoint      `json:"telemetry"`
	GPSOutages      []simulator.GPSOutage `json:"gpsOutages"`
}

func (a *SimulationAnalytics) list(w http.ResponseWriter, _ *http.Request, _ map[string]string) {
	writeSimulationJSON(w, struct {
		Trips []simulator.TripSummary `json:"trips"`
	}{Trips: a.sim.Trips()})
}

func (a *SimulationAnalytics) get(w http.ResponseWriter, _ *http.Request, path map[string]string) {
	trip, ok := a.sim.Trip(path["trip_id"])
	if !ok {
		http.Error(w, "Рейс симуляции не найден", http.StatusNotFound)
		return
	}
	report := assessment.AnalyzeSimulationTrip(trip.Route, trip.Checkpoints, trip.Samples, trip.FinishedAt != nil)
	at := func(index int) *time.Time {
		if index < 0 || index >= len(trip.Samples) {
			return nil
		}
		return &trip.Samples[index].At
	}
	detail := simulationTripAnalytics{
		TripSummary:     trip.TripSummary,
		FirstObservedAt: at(0), LastObservedAt: at(len(trip.Samples) - 1),
		Telemetry: make([]telemetryPoint, 0, len(trip.Samples)), GPSOutages: trip.Outages,
		Report: tripAssessment{Report: report, Deviations: make([]timedDeviation, 0, len(report.Deviations))},
	}
	if !trip.Partial {
		detail.PlannedAt = &trip.StartedAt
	}
	outage := 0
	for i, sample := range trip.Samples {
		point := telemetryPoint{
			At: sample.At, SpeedKMH: sample.SpeedKMH,
			DistanceM: assessment.DistanceToRoute(trip.Route.Line.Points, sample.Position),
		}
		for outage < len(trip.Outages) && !trip.Outages[outage].End.After(sample.At) {
			point.GapBefore = point.GapBefore || i > 0 && trip.Outages[outage].Start.After(trip.Samples[i-1].At)
			outage++
		}
		detail.Telemetry = append(detail.Telemetry, point)
	}
	for _, event := range report.Deviations {
		detail.Report.Deviations = append(detail.Report.Deviations, timedDeviation{
			Deviation: event, StartedAt: at(event.StartIndex), EndedAt: at(event.EndIndex),
		})
	}
	writeSimulationJSON(w, detail)
}

func writeSimulationJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(value)
}
