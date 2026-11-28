package tile

import (
	"context"
	"errors"
	"time"

	infra "surgut-transit/internal/error/tile/infrastructure"
	tilemodel "surgut-transit/internal/model/tile"
)

// PrefetchStats — итог прогрева.
type PrefetchStats struct {
	Total, Cached, Fetched, Failed int
	Stopped                        bool
}

// Prefetch прогревает кэш при старте: все тайлы масштабов MinZoom..Prefetch.MaxZoom
// в границах карты, которых ещё нет на диске (уже скачанные не трогаются).
// Запросы идут не чаще Prefetch.RatePerSec; если upstream отвечает 429/403,
// прогрев останавливается. Блокируется до конца прогрева или отмены ctx.
func (s *Service) Prefetch(ctx context.Context) PrefetchStats {
	var st PrefetchStats
	p := s.cfg.Prefetch
	if !p.Enabled || p.MaxZoom < s.cfg.MinZoom {
		return st
	}

	var todo []tilemodel.Coord
	for z := s.cfg.MinZoom; z <= p.MaxZoom; z++ {
		x0, y0, x1, y1 := TileRange(s.cfg.Bounds, z)
		for x := x0; x <= x1; x++ {
			for y := y0; y <= y1; y++ {
				st.Total++
				t := tilemodel.Coord{Z: z, X: x, Y: y}
				if s.repo.Has(t) {
					st.Cached++

					continue
				}
				todo = append(todo, t)
			}
		}
	}

	log := s.logger.With().Int("min_zoom", s.cfg.MinZoom).Int("max_zoom", p.MaxZoom).Logger()
	if len(todo) == 0 {
		log.Info().Str("code", "tiles_prefetch_done").Int("total", st.Total).
			Msg("Тайлы: прогрев не нужен, все обзорные тайлы уже в кэше")

		return st
	}
	eta := time.Duration(float64(len(todo))/p.RatePerSec) * time.Second
	log.Info().
		Str("code", "tiles_prefetch_start").
		Int("total", st.Total).
		Int("cached", st.Cached).
		Int("to_fetch", len(todo)).
		Float64("rate_per_sec", p.RatePerSec).
		Dur("eta", eta).
		Msg("Тайлы: прогрев кэша в фоне")

	ticker := time.NewTicker(time.Duration(float64(time.Second) / p.RatePerSec))
	defer ticker.Stop()

	for i, t := range todo {
		select {
		case <-ctx.Done():
			st.Stopped = true
			log.Info().Str("code", "tiles_prefetch_cancelled").Int("fetched", st.Fetched).Msg("Тайлы: прогрев прерван")

			return st
		case <-ticker.C:
		}

		if _, err := s.fetchOnce(ctx, t); err != nil {
			st.Failed++
			if errors.Is(err, infra.ErrThrottled) {
				st.Stopped = true
				log.Warn().Err(err).Str("code", "tiles_prefetch_throttled").Int("fetched", st.Fetched).
					Msg("Тайлы: upstream просит сбавить темп, прогрев остановлен; тайлы подгрузятся по мере просмотра")

				return st
			}
			if ctx.Err() != nil {
				st.Stopped = true

				return st
			}
		} else {
			st.Fetched++
		}
		if (i+1)%250 == 0 {
			log.Info().Str("code", "tiles_prefetch_progress").Int("done", i+1).Int("of", len(todo)).
				Int("failed", st.Failed).Msg("Тайлы: прогрев идёт")
		}
	}

	log.Info().
		Str("code", "tiles_prefetch_done").
		Int("fetched", st.Fetched).
		Int("failed", st.Failed).
		Int("cached_before", st.Cached).
		Msg("Тайлы: прогрев завершён")

	return st
}
