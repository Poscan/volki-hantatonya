package http

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"google.golang.org/grpc"

	"surgut-transit/internal/roadnet"
	"surgut-transit/internal/service/assessment"
)

type ScenarioDemo struct {
	routes routes
	graph  *roadnet.Graph
}

func NewScenarioDemo(routes routes, graph *roadnet.Graph) *ScenarioDemo {
	return &ScenarioDemo{routes: routes, graph: graph}
}

func (d *ScenarioDemo) Register(*grpc.Server) {}

func (d *ScenarioDemo) RegisterGateway(_ context.Context, mux *runtime.ServeMux, _ string, _ []grpc.DialOption) error {
	return mux.HandlePath(http.MethodPost, "/api/v1/demo/trip/scenario", d.serve)
}

type scenarioEventRequest struct {
	TripID          string  `json:"tripId"`
	Kind            string  `json:"kind"`
	AtSeconds       int64   `json:"atSeconds"`
	DurationSeconds int64   `json:"durationSeconds"`
	Intensity       float64 `json:"intensity"`
}

type scenarioRequest struct {
	RouteID    string                 `json:"routeId"`
	TripID     string                 `json:"tripId"`
	VehicleID  string                 `json:"vehicleId"`
	PlannedAt  time.Time              `json:"plannedAt"`
	Seed       uint64                 `json:"seed"`
	ThresholdM *float64               `json:"thresholdM"`
	Events     []scenarioEventRequest `json:"events"`
}

func (d *ScenarioDemo) serve(w http.ResponseWriter, r *http.Request, _ map[string]string) {
	const maxBodyBytes = 64 << 10
	body := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	body.DisallowUnknownFields()
	var req scenarioRequest
	if err := body.Decode(&req); err != nil || body.Decode(new(json.RawMessage)) != io.EOF {
		http.Error(w, "Ожидается один JSON-объект сценария размером до 64 КиБ", http.StatusBadRequest)
		return
	}
	if req.RouteID == "" {
		http.Error(w, "Нужен routeId", http.StatusBadRequest)
		return
	}
	route := d.routes.FindByID(req.RouteID)
	if route == nil {
		http.Error(w, "Маршрут не найден", http.StatusNotFound)
		return
	}

	cfg := assessment.ScenarioConfig{
		TripID: req.TripID, VehicleID: req.VehicleID, PlannedAt: req.PlannedAt, Seed: req.Seed,
		Events: make([]assessment.ScenarioEvent, 0, len(req.Events)),
	}
	limit := int64(assessment.MaxScenarioTime / time.Second)
	for _, event := range req.Events {
		if event.AtSeconds < 0 || event.AtSeconds > limit || event.DurationSeconds < 0 || event.DurationSeconds > limit {
			http.Error(w, "Момент и длительность должны быть в пределах суток", http.StatusBadRequest)
			return
		}
		cfg.Events = append(cfg.Events, assessment.ScenarioEvent{
			TripID: event.TripID, Kind: event.Kind, At: time.Duration(event.AtSeconds) * time.Second,
			Duration: time.Duration(event.DurationSeconds) * time.Second, Intensity: event.Intensity,
		})
	}
	threshold := float64(assessment.DemoThresholdM)
	if req.ThresholdM != nil {
		threshold = *req.ThresholdM
	}
	trip, err := assessment.GenerateScenario(route, d.graph, cfg, threshold)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, assessment.ErrNoDetour) {
			status = http.StatusUnprocessableEntity
		}
		http.Error(w, err.Error(), status)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(trip)
}
