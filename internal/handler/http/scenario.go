package http

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

type scenarioActionRequest struct {
	Kind            string  `json:"kind"`
	AtSeconds       int64   `json:"atSeconds"`
	DurationSeconds int64   `json:"durationSeconds"`
	Intensity       float64 `json:"intensity"`
}

func (a scenarioActionRequest) event() (assessment.ScenarioEvent, error) {
	limit := int64(assessment.MaxScenarioTime / time.Second)
	if a.AtSeconds < 0 || a.AtSeconds > limit || a.DurationSeconds < 0 || a.DurationSeconds > limit {
		return assessment.ScenarioEvent{}, fmt.Errorf("момент и длительность должны быть в пределах суток")
	}
	return assessment.ScenarioEvent{
		Kind: a.Kind, At: time.Duration(a.AtSeconds) * time.Second,
		Duration: time.Duration(a.DurationSeconds) * time.Second, Intensity: a.Intensity,
	}, nil
}

type scenarioEventRequest struct {
	TripID string `json:"tripId"`
	scenarioActionRequest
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
	var req *scenarioRequest
	if !decodeScenarioRequest(w, r, &req) || req == nil {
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
	for _, action := range req.Events {
		event, err := action.event()
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		event.TripID = action.TripID
		cfg.Events = append(cfg.Events, event)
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

func decodeScenarioRequest(w http.ResponseWriter, r *http.Request, dst any) bool {
	const maxBodyBytes = 64 << 10
	body := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	body.DisallowUnknownFields()
	return body.Decode(dst) == nil && body.Decode(new(json.RawMessage)) == io.EOF
}
