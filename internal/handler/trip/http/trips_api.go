package http

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"google.golang.org/grpc"

	"surgut-transit/internal/error/trip/domain"
	"surgut-transit/internal/helper"
	tripmodel "surgut-transit/internal/model/trip"
	"surgut-transit/internal/service/trip"
)

// TripsAPIHandler — вкладка «Аналитика»: рейсы симуляции и отчёт по рейсу.
type TripsAPIHandler struct {
	trips *trip.Service
}

func NewTripsAPIHandler(trips *trip.Service) *TripsAPIHandler {
	return &TripsAPIHandler{trips: trips}
}

func (h *TripsAPIHandler) Register(*grpc.Server) {}

func (h *TripsAPIHandler) RegisterGateway(_ context.Context, mux *runtime.ServeMux, _ string, _ []grpc.DialOption) error {
	const trips = "/api/v1/simulation/trips"
	if err := mux.HandlePath(http.MethodGet, trips, h.list); err != nil {
		return err
	}

	return mux.HandlePath(http.MethodGet, trips+"/{trip_id}", h.get)
}

func (h *TripsAPIHandler) list(w http.ResponseWriter, _ *http.Request, _ map[string]string) {
	helper.WriteJSON(w, struct {
		Trips []tripmodel.Summary `json:"trips"`
	}{Trips: h.trips.List()})
}

func (h *TripsAPIHandler) get(w http.ResponseWriter, r *http.Request, path map[string]string) {
	thresholdM, ok := requestedThreshold(r)
	if !ok {
		http.Error(w, fmt.Sprintf("thresholdM: число от %d до %d", trip.MinThresholdM, trip.MaxThresholdM), http.StatusBadRequest)

		return
	}
	analytics, err := h.trips.Analytics(path["trip_id"], thresholdM)
	switch {
	case errors.As(err, new(*domain.TripNotFoundError)):
		http.Error(w, "Рейс симуляции не найден", http.StatusNotFound)

		return
	case err != nil:
		http.Error(w, "Не удалось собрать аналитику рейса", http.StatusInternalServerError)

		return
	}

	helper.WriteJSON(w, analytics)
}

func requestedThreshold(r *http.Request) (float64, bool) {
	value := r.URL.Query().Get("thresholdM")
	if value == "" {
		return 0, true
	}
	thresholdM, err := strconv.ParseFloat(value, 64)
	if err != nil || !trip.IsValidThreshold(thresholdM) {
		return 0, false
	}
	return thresholdM, true
}
