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
		TurnRestrictionsAvailable bool                `json:"turnRestrictionsAvailable"`
	}{h.planner.Stops(), planner.MaxStops, h.planner.TurnRestrictionsAvailable()})
}

type planRequest struct {
	Number      string   `json:"number"`
	StopIDs     []string `json:"stopIds"`
	DepartureAt string   `json:"departureAt"`
	UseTraffic  bool     `json:"useTraffic"`
}

func (h *PlannerAPIHandler) plan(w http.ResponseWriter, r *http.Request, _ map[string]string) {
	var req planRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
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

	plan, err := h.planner.PlanRoundTrip(req.Number, req.StopIDs, departureAt, req.UseTraffic)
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
