package http

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"strconv"
	"strings"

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
	// здания меняются редко: сутки из кэша браузера, затем перепроверка по ETag
	etag := fmt.Sprintf(`"%x"`, sha256.Sum256(data))
	w.Header().Set("Cache-Control", "public, max-age=86400, stale-while-revalidate=604800")
	w.Header().Set("ETag", etag)
	if strings.Contains(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)

		return
	}
	w.Header().Set("Content-Type", "application/geo+json")
	w.Header().Set("Content-Encoding", "gzip")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	_, _ = w.Write(data)
}
