// Package building — здания для 3D-карты: из кэша на диске, а при первом
// обращении — из OpenStreetMap.
package building

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"os"
	"sync"

	"github.com/rs/zerolog"

	"surgut-transit/internal/error/building/infrastructure"
	"surgut-transit/internal/service"
)

type Service struct {
	client service.BuildingClient
	repo   service.BuildingRepository
	logger *zerolog.Logger

	mu   sync.Mutex
	data []byte
}

func NewService(client service.BuildingClient, repo service.BuildingRepository, logger *zerolog.Logger) *Service {
	return &Service{client: client, repo: repo, logger: logger}
}

// Warm готовит здания при старте, чтобы первый клиент не ждал выгрузку из OSM.
func (s *Service) Warm(ctx context.Context) {
	if _, err := s.GeoJSON(ctx); err != nil {
		s.logger.Warn().Err(err).Str("code", "buildings_warm_error").Msg("Здания: не удалось подготовить при старте")
	}
}

// GeoJSON — здания в GeoJSON, сжатом gzip. Одновременные запросы ждут одну выгрузку.
func (s *Service) GeoJSON(ctx context.Context) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.data != nil {
		return s.data, nil
	}
	data, err := s.repo.Find()
	if err == nil {
		s.data = data

		return data, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		s.logger.Warn().Err(err).Str("code", "buildings_cache_error").Msg("Здания: кэш не читается, выгружаю заново")
	}

	// уход клиента не прерывает долгую выгрузку: она пригодится следующему
	buildings, err := s.client.GetBuildings(context.WithoutCancel(ctx))
	if err != nil {
		return nil, infrastructure.NewFetchBuildingsError(err)
	}
	var buffer bytes.Buffer
	zw := gzip.NewWriter(&buffer)
	if err := json.NewEncoder(zw).Encode(buildings); err != nil {
		return nil, infrastructure.NewFetchBuildingsError(err)
	}
	if err := zw.Close(); err != nil {
		return nil, infrastructure.NewFetchBuildingsError(err)
	}
	s.data = buffer.Bytes()
	if err := s.repo.Save(s.data); err != nil {
		s.logger.Warn().Err(err).Str("code", "buildings_cache_write_error").Msg("Здания: не удалось сохранить кэш")
	}
	s.logger.Info().Str("code", "buildings_loaded").Int("buildings", len(buildings.Features)).Msg("Здания выгружены из OSM")

	return s.data, nil
}
