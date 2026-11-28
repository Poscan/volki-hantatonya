package http

import (
	"context"
	"errors"
	"net/http"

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

func (h *TripsAPIHandler) get(w http.ResponseWriter, _ *http.Request, path map[string]string) {
	analytics, err := h.trips.Analytics(path["trip_id"])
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
