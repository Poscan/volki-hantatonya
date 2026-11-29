package http

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"github.com/rs/zerolog"
	"google.golang.org/grpc"

	"surgut-transit/internal/error/planner/domain"
	"surgut-transit/internal/helper"
	plannermodel "surgut-transit/internal/model/planner"
	"surgut-transit/internal/service/planner"
	"surgut-transit/pkg/geo"
)

// PlannerAPIHandler — вкладка «Симуляции»: остановки и рейс по выбранным остановкам.
type PlannerAPIHandler struct {
	logger  *zerolog.Logger
	planner *planner.Service
}

func NewPlannerAPIHandler(logger *zerolog.Logger, planner *planner.Service) *PlannerAPIHandler {
	return &PlannerAPIHandler{logger: logger, planner: planner}
}

func (h *PlannerAPIHandler) Register(*grpc.Server) {}

func (h *PlannerAPIHandler) RegisterGateway(_ context.Context, mux *runtime.ServeMux, _ string, _ []grpc.DialOption) error {
	if err := mux.HandlePath(http.MethodGet, "/api/v1/simulation/stops", h.stops); err != nil {
		return err
	}

	return mux.HandlePath(http.MethodPost, "/api/v1/simulation/route", h.plan)
}

func (h *PlannerAPIHandler) stops(w http.ResponseWriter, _ *http.Request, _ map[string]string) {
	helper.WriteJSON(w, struct {
		Stops                     []plannermodel.Stop `json:"stops"`
		MaxStops                  int                 `json:"maxStops"`
		MinBuses                  int                 `json:"minBuses"`
		MaxBuses                  int                 `json:"maxBuses"`
		MinIntervalSeconds        int                 `json:"minIntervalSeconds"`
		MaxIntervalSeconds        int                 `json:"maxIntervalSeconds"`
		TurnRestrictionsAvailable bool                `json:"turnRestrictionsAvailable"`
	}{
		Stops: h.planner.Stops(), MaxStops: planner.MaxStops,
		MinBuses: planner.MinBuses, MaxBuses: planner.MaxBuses,
		MinIntervalSeconds: planner.MinIntervalSeconds, MaxIntervalSeconds: planner.MaxIntervalSeconds,
		TurnRestrictionsAvailable: h.planner.TurnRestrictionsAvailable(),
	})
}

const maxPlanRequestBytes = 16384

type closureRequest struct {
	Lat         float64  `json:"lat"`
	Lon         float64  `json:"lon"`
	FromSeconds float64  `json:"fromSeconds"`
	ToSeconds   *float64 `json:"toSeconds"`
}

type planRequest struct {
	Number      string           `json:"number"`
	StopIDs     []string         `json:"stopIds"`
	DepartureAt string           `json:"departureAt"`
	UseTraffic  bool             `json:"useTraffic"`
	Closures    []closureRequest `json:"closures"`
	Buses       int              `json:"buses"`
	IntervalSec float64          `json:"intervalSeconds"`
}

func (r planRequest) closures() []plannermodel.Closure {
	closures := make([]plannermodel.Closure, 0, len(r.Closures))
	for _, closure := range r.Closures {
		closures = append(closures, plannermodel.Closure{
			Position:    geo.Point{Lat: closure.Lat, Lon: closure.Lon},
			FromSeconds: closure.FromSeconds,
			ToSeconds:   closure.ToSeconds,
		})
	}
	return closures
}

func (r planRequest) busCount() int {
	if r.Buses == 0 {
		return 1
	}
	return r.Buses
}

func (h *PlannerAPIHandler) plan(w http.ResponseWriter, r *http.Request, _ map[string]string) {
	var req planRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxPlanRequestBytes))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&req) != nil || decoder.Decode(new(json.RawMessage)) != io.EOF {
		http.Error(w, "Некорректные параметры маршрута", http.StatusBadRequest)

		return
	}

	var departureAt *time.Time
	if req.DepartureAt != "" {
		parsed, err := time.Parse(time.RFC3339, req.DepartureAt)
		if err != nil {
			http.Error(w, "Укажите корректное время старта", http.StatusBadRequest)

			return
		}
		departureAt = &parsed
	}

	plan, err := h.planner.PlanConvoy(req.Number, req.StopIDs, departureAt, req.UseTraffic, req.closures(), req.busCount(), req.IntervalSec)
	if err != nil {
		// фронт показывает текст ошибки пользователю
		status := http.StatusUnprocessableEntity
		if errors.As(err, new(*domain.TurnRestrictionsUnavailableError)) {
			status = http.StatusServiceUnavailable
		}
		h.logger.Debug().Err(err).Str("code", "planner_plan_rejected").Msg("Планировщик: рейс не построен")
		http.Error(w, err.Error(), status)

		return
	}

	helper.WriteJSON(w, plan)
}
