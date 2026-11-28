package http

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"google.golang.org/grpc"

	"surgut-transit/internal/service/traffic"
)

// TrafficAPIHandler — слой загруженности дорог для карты «Симуляций».
type TrafficAPIHandler struct {
	layer traffic.Layer
}

func NewTrafficAPIHandler(layer traffic.Layer) *TrafficAPIHandler {
	return &TrafficAPIHandler{layer: layer}
}

func (h *TrafficAPIHandler) Register(*grpc.Server) {}

func (h *TrafficAPIHandler) RegisterGateway(_ context.Context, mux *runtime.ServeMux, _ string, _ []grpc.DialOption) error {
	return mux.HandlePath(http.MethodGet, "/api/v1/simulation/traffic", h.get)
}

func (h *TrafficAPIHandler) get(w http.ResponseWriter, _ *http.Request, _ map[string]string) {
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(h.layer)
}
