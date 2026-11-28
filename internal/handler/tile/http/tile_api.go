package http

import (
	"context"
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"github.com/rs/zerolog"
	"google.golang.org/grpc"

	tiledomain "surgut-transit/internal/error/tile/domain"
	tilemodel "surgut-transit/internal/model/tile"
	"surgut-transit/internal/service/tile"
)

// tilesPath — откуда фронт берёт тайлы карты: /tiles/{z}/{x}/{y}.png
const tilesPath = "/tiles"

// TileAPIHandler отдаёт тайлы карты из кэша сервера (с подкачкой из OpenStreetMap).
type TileAPIHandler struct {
	tiles  *tile.Service
	logger *zerolog.Logger
}

func NewTileAPIHandler(logger *zerolog.Logger, tiles *tile.Service) *TileAPIHandler {
	return &TileAPIHandler{tiles: tiles, logger: logger}
}

func (h *TileAPIHandler) Register(*grpc.Server) {}

func (h *TileAPIHandler) RegisterGateway(_ context.Context, mux *runtime.ServeMux, _ string, _ []grpc.DialOption) error {
	return mux.HandlePath(http.MethodGet, tilesPath+"/{z}/{x}/{y}", h.get)
}

func (h *TileAPIHandler) get(w http.ResponseWriter, r *http.Request, params map[string]string) {
	coord, ok := parseCoord(params)
	if !ok {
		http.Error(w, "bad tile address", http.StatusBadRequest)

		return
	}

	result, err := h.tiles.Get(r.Context(), coord)
	switch {
	case errors.As(err, new(*tiledomain.OutOfRangeError)):
		http.Error(w, "tile is outside the map area", http.StatusNotFound)

		return
	case err != nil:
		h.logger.Warn().Err(err).Str("code", "tiles_upstream_error").Str("tile", coord.String()).
			Msg("Тайлы: не удалось получить тайл")
		w.Header().Set("Retry-After", "30")
		http.Error(w, "tile upstream unavailable", http.StatusBadGateway)

		return
	}

	maxAge := int(math.Max(60, time.Until(result.Expires).Seconds()))
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "public, max-age="+strconv.Itoa(maxAge))
	w.Header().Set("X-Tile-Cache", string(result.Source))
	w.Header().Set("Content-Length", strconv.Itoa(len(result.Data)))
	_, _ = w.Write(result.Data)
}

// parseCoord — z, x и y из пути; y приходит как «123.png».
func parseCoord(params map[string]string) (tilemodel.Coord, bool) {
	z, errZ := strconv.Atoi(params["z"])
	x, errX := strconv.Atoi(params["x"])
	yRaw, ok := strings.CutSuffix(params["y"], ".png")
	if !ok {
		return tilemodel.Coord{}, false
	}
	y, errY := strconv.Atoi(yRaw)
	if errZ != nil || errX != nil || errY != nil || z < 0 || x < 0 || y < 0 {
		return tilemodel.Coord{}, false
	}

	return tilemodel.Coord{Z: z, X: x, Y: y}, true
}
