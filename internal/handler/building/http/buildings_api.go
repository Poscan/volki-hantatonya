package http

import (
	"context"
	"net/http"

	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"github.com/rs/zerolog"
	"google.golang.org/grpc"

	"surgut-transit/internal/service/building"
)

// BuildingsAPIHandler — здания для 3D-карты «Симуляций».
type BuildingsAPIHandler struct {
	logger    *zerolog.Logger
	buildings *building.Service
}

func NewBuildingsAPIHandler(logger *zerolog.Logger, buildings *building.Service) *BuildingsAPIHandler {
	return &BuildingsAPIHandler{logger: logger, buildings: buildings}
}

func (h *BuildingsAPIHandler) Register(*grpc.Server) {}

func (h *BuildingsAPIHandler) RegisterGateway(_ context.Context, mux *runtime.ServeMux, _ string, _ []grpc.DialOption) error {
	return mux.HandlePath(http.MethodGet, "/api/v1/buildings", h.get)
}

func (h *BuildingsAPIHandler) get(w http.ResponseWriter, r *http.Request, _ map[string]string) {
	data, err := h.buildings.GeoJSON(r.Context())
	if err != nil {
		h.logger.Warn().Err(err).Str("code", "buildings_unavailable").Msg("Здания недоступны")
		http.Error(w, "Здания временно недоступны", http.StatusBadGateway)

		return
	}
	w.Header().Set("Content-Type", "application/geo+json")
	w.Header().Set("Content-Encoding", "gzip")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	_, _ = w.Write(data)
}
