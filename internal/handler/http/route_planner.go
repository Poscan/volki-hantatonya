package http

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"google.golang.org/grpc"

	routesvc "surgut-transit/internal/service/routes"
)

type RoutePlanner struct{ planner *routesvc.Planner }

func NewRoutePlanner(planner *routesvc.Planner) *RoutePlanner { return &RoutePlanner{planner: planner} }

func (h *RoutePlanner) Register(*grpc.Server) {}

func (h *RoutePlanner) RegisterGateway(_ context.Context, mux *runtime.ServeMux, _ string, _ []grpc.DialOption) error {
	if err := mux.HandlePath(http.MethodGet, "/api/v1/simulation/stops", h.stops); err != nil {
		return err
	}
	return mux.HandlePath(http.MethodPost, "/api/v1/simulation/route", h.plan)
}

func (h *RoutePlanner) stops(w http.ResponseWriter, _ *http.Request, _ map[string]string) {
	writeSimulationJSON(w, struct {
		Stops    []routesvc.PlannerStop `json:"stops"`
		MaxStops int                    `json:"maxStops"`
	}{h.planner.Stops(), routesvc.MaxPlannerStops})
}

func (h *RoutePlanner) plan(w http.ResponseWriter, r *http.Request, _ map[string]string) {
	var request struct {
		Number      string   `json:"number"`
		StopIDs     []string `json:"stopIds"`
		DepartureAt string   `json:"departureAt"`
		UseTraffic  bool     `json:"useTraffic"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&request) != nil || decoder.Decode(new(json.RawMessage)) != io.EOF {
		http.Error(w, "Некорректные параметры маршрута", http.StatusBadRequest)
		return
	}
	today := time.Now().In(surgut)
	departure := time.Date(today.Year(), today.Month(), today.Day(), 8, 0, 0, 0, surgut)
	if request.DepartureAt != "" {
		parsed, err := time.Parse(time.RFC3339, request.DepartureAt)
		if err != nil {
			http.Error(w, "Укажите корректное время старта", http.StatusBadRequest)
			return
		}
		departure = parsed.In(surgut)
	}
	plan, err := h.planner.PlanRoundTrip(request.Number, request.StopIDs, departure, request.UseTraffic)
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	writeSimulationJSON(w, plan)
}
