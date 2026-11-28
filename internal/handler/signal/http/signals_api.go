package http

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"google.golang.org/grpc"

	"surgut-transit/internal/service/signal"
)

// SignalsAPIHandler — светофоры OSM и цикл фаз для карт.
type SignalsAPIHandler struct {
	signals *signal.Service
}

func NewSignalsAPIHandler(signals *signal.Service) *SignalsAPIHandler {
	return &SignalsAPIHandler{signals: signals}
}

func (h *SignalsAPIHandler) Register(*grpc.Server) {}

func (h *SignalsAPIHandler) RegisterGateway(_ context.Context, mux *runtime.ServeMux, _ string, _ []grpc.DialOption) error {
	return mux.HandlePath(http.MethodGet, "/api/v1/traffic-signals", h.get)
}

func (h *SignalsAPIHandler) get(w http.ResponseWriter, _ *http.Request, _ map[string]string) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(h.signals.Signals())
}
