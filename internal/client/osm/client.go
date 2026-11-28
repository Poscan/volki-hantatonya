// Package osm — клиент OpenStreetMap: выгружает дорожную сеть, остановки,
// маршруты, светофоры и запреты поворотов через Overpass API один раз и
// сохраняет их в бинарный файл (gob + gzip); следующие запуски читают данные
// из файла и в сеть не ходят.
package osm

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/rs/zerolog"
)

type Client struct {
	config Config
	logger *zerolog.Logger
}

func NewClient(config Config, logger *zerolog.Logger) *Client {
	return &Client{config: config, logger: logger}
}

// GetRoadNetwork читает дорожную сеть из бинарного кэша, а если его нет — один раз
// выгружает из Overpass и сохраняет в кэш.
func (c *Client) GetRoadNetwork(ctx context.Context) (*Data, error) {
	cfg, logger := c.config, c.logger
	if err := cfg.Validate(); err != nil {
		return nil, err
	}

	if cfg.CachePath != "" {
		data, err := ReadCache(cfg.CachePath)
		switch {
		case err == nil:
			data = upgradeRestrictionCache(ctx, cfg, data, logger)
			loadCachedTrafficSignals(ctx, cfg, data, logger)
			data.Source = "cache:" + cfg.CachePath
			logger.Info().
				Str("code", "osm_cache_loaded").
				Str("path", cfg.CachePath).
				Int("nodes", len(data.Nodes)).
				Int("ways", len(data.Ways)).
				Int("turn_restrictions", len(data.TurnRestrictions)).
				Str("osm_timestamp", data.Timestamp).
				Msg("OSM: дорожная сеть загружена из файла")

			return data, nil
		case errors.Is(err, os.ErrNotExist):
		default:
			// битый или устаревший файл не должен ронять сервис: выгрузим заново
			logger.Warn().Err(err).Str("code", "osm_cache_invalid").Str("path", cfg.CachePath).
				Msg("OSM: файл кэша не читается, выгружаю дороги заново")
		}
	}

	if len(cfg.OverpassURLs) == 0 {
		return nil, fmt.Errorf("osm: cache %s not found and overpass_urls is empty", cfg.CachePath)
	}

	data, err := fetchAny(ctx, cfg, logger)
	if err != nil {
		return nil, err
	}

	if cfg.CachePath != "" {
		if err := WriteCache(cfg.CachePath, data); err != nil {
			logger.Warn().Err(err).Str("code", "osm_cache_write_error").Msg("OSM: не удалось сохранить кэш")
		} else {
			logger.Info().Str("code", "osm_cache_saved").Str("path", cfg.CachePath).
				Msg("OSM: дорожная сеть сохранена в файл, следующие запуски пойдут без сети")
		}
	}

	return data, nil
}

// fetchAny обходит зеркала Overpass по кругу cfg.Attempts раз с паузой между кругами.
func fetchAny(ctx context.Context, cfg Config, logger *zerolog.Logger) (*Data, error) {
	attempts := cfg.Attempts
	if attempts <= 0 {
		attempts = 3
	}
	client := newHTTPClient(cfg.Timeout)
	query := Query(cfg)

	var errs []error
	for attempt := 1; attempt <= attempts; attempt++ {
		if attempt > 1 {
			pause := time.Duration(attempt-1) * 5 * time.Second
			logger.Info().Str("code", "osm_fetch_retry").Int("attempt", attempt).Dur("pause", pause).
				Msg("OSM: все зеркала недоступны, повторяю")
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(pause):
			}
		}

		for _, endpoint := range cfg.OverpassURLs {
			logger.Info().
				Str("code", "osm_fetch_start").
				Str("endpoint", endpoint).
				Int("attempt", attempt).
				Any("bbox", cfg.BBox).
				Msg("OSM: выгрузка дорожной сети из Overpass, это может занять пару минут")

			started := time.Now()
			data, err := fetch(ctx, client, endpoint, query, cfg.Timeout)
			if err != nil {
				logger.Warn().Err(err).Str("code", "osm_fetch_error").Str("endpoint", endpoint).
					Int("attempt", attempt).Dur("took", time.Since(started)).Msg("OSM: ошибка выгрузки")
				errs = append(errs, fmt.Errorf("%s (attempt %d): %w", endpoint, attempt, err))
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}

				continue
			}
			data.Source = endpoint

			logger.Info().
				Str("code", "osm_fetch_finish").
				Str("endpoint", endpoint).
				Int("nodes", len(data.Nodes)).
				Int("ways", len(data.Ways)).
				Int("turn_restrictions", len(data.TurnRestrictions)).
				Dur("took", time.Since(started)).
				Msg("OSM: дорожная сеть выгружена")

			return data, nil
		}
	}

	return nil, fmt.Errorf("osm: overpass fetch failed: %w", errors.Join(errs...))
}

// newHTTPClient — клиент с быстрым отказом на подключении: недоступное зеркало
// не должно съедать весь таймаут запроса.
