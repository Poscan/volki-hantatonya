package http

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"google.golang.org/grpc"

	"surgut-transit/internal/service/traffic"
)

type RoadTraffic struct {
	layer traffic.Layer
}

func NewRoadTraffic(layer traffic.Layer) *RoadTraffic {
	return &RoadTraffic{layer: layer}
}

func (h *RoadTraffic) Register(*grpc.Server) {}

func (h *RoadTraffic) RegisterGateway(_ context.Context, mux *runtime.ServeMux, _ string, _ []grpc.DialOption) error {
	return mux.HandlePath(http.MethodGet, "/api/v1/simulation/traffic", h.get)
}

func (h *RoadTraffic) get(w http.ResponseWriter, _ *http.Request, _ map[string]string) {
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(h.layer)
}
