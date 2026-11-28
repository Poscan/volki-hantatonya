package http

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"

	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"github.com/rs/zerolog"
	"google.golang.org/grpc"

	"surgut-transit/internal/repository/runhistory"
	"surgut-transit/internal/service/assessment"
	"surgut-transit/internal/service/trackmatch"
)

type TrackMatching struct {
	client *trackmatch.Client
	runs   *runhistory.Store
	log    *zerolog.Logger
}

func NewTrackMatching(client *trackmatch.Client, runs *runhistory.Store, log *zerolog.Logger) *TrackMatching {
	return &TrackMatching{client: client, runs: runs, log: log}
}

func (h *TrackMatching) Register(*grpc.Server) {}

func (h *TrackMatching) RegisterGateway(_ context.Context, mux *runtime.ServeMux, _ string, _ []grpc.DialOption) error {
	if err := mux.HandlePath(http.MethodPost, "/api/v1/demo/track-match", h.matchSamples); err != nil {
		return err
	}
	return mux.HandlePath(http.MethodGet, "/api/v1/demo/runs/{run_id}/trips/{trip_id}/track-match", h.matchSavedTrip)
}

func (h *TrackMatching) matchSamples(w http.ResponseWriter, r *http.Request, _ map[string]string) {
	const maxBodyBytes = 2 << 20
	var input struct {
		Samples []assessment.Sample `json:"samples"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	err := decoder.Decode(&input)
	if err == nil {
		if extra := decoder.Decode(new(json.RawMessage)); !errors.Is(extra, io.EOF) {
			err = extra
			if err == nil {
				err = errors.New("unexpected data after samples")
			}
		}
	}
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge) || len(input.Samples) > trackmatch.MaxSamples:
		http.Error(w, "Слишком большой GPS-трек", http.StatusRequestEntityTooLarge)
	case err != nil || input.Samples == nil:
		http.Error(w, "Ожидается массив GPS-точек samples", http.StatusBadRequest)
	default:
		h.match(w, r, input.Samples)
	}
}

func (h *TrackMatching) matchSavedTrip(w http.ResponseWriter, r *http.Request, path map[string]string) {
	samples, err := h.runs.TripSamples(path["run_id"], path["trip_id"])
	if errors.Is(err, fs.ErrNotExist) {
		http.Error(w, "Завершённый рейс не найден", http.StatusNotFound)
		return
	}
	if err != nil {
		h.log.Error().Err(err).Msg("Не удалось прочитать GPS завершённого рейса")
		http.Error(w, "Не удалось прочитать GPS завершённого рейса", http.StatusInternalServerError)
		return
	}
	h.match(w, r, samples)
}

func (h *TrackMatching) match(w http.ResponseWriter, r *http.Request, samples []assessment.Sample) {
	result, err := h.client.Match(r.Context(), samples)
	if r.Context().Err() != nil {
		return
	}
	if err != nil {
		h.log.Warn().Err(err).Msg("Привязка GPS к дорогам выполнена не полностью")
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(result)
}
