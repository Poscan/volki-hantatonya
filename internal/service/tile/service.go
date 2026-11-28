package tile

import (
	"context"
	"errors"
	"math"
	"sync"
	"time"

	"github.com/rs/zerolog"

	tileclient "surgut-transit/internal/client/tile"
	"surgut-transit/internal/error/tile/domain"
	tilemodel "surgut-transit/internal/model/tile"
	"surgut-transit/internal/service"
	"surgut-transit/pkg/geo"
)

// revalidateCooldown — устаревший тайл перепроверяется не чаще этого
const revalidateCooldown = 5 * time.Minute

// Service — тайлы из кэша на диске с подкачкой с сервера тайлов.
type Service struct {
	cfg    Config
	client service.TileClient
	repo   service.TileRepository
	logger *zerolog.Logger
	now    func() time.Time

	// sem ограничивает одновременные запросы к серверу тайлов
	sem chan struct{}
	// bg — фоновые обновления устаревших тайлов
	bg sync.WaitGroup

	mu       sync.Mutex
	inflight map[tilemodel.Coord]*call
	// revalidated — когда устаревший тайл последний раз перепроверялся
	revalidated map[tilemodel.Coord]time.Time
}

type call struct {
	done chan struct{}
	tile *tilemodel.Tile
	err  error
}

// NewService — кэш по конфигу; ограничения правил OSMF уже применены в cfg (Effective).
func NewService(cfg Config, client service.TileClient, repo service.TileRepository, logger *zerolog.Logger) *Service {
	return &Service{
		cfg:         cfg,
		client:      client,
		repo:        repo,
		logger:      logger,
		now:         time.Now,
		sem:         make(chan struct{}, cfg.MaxConcurrent),
		inflight:    map[tilemodel.Coord]*call{},
		revalidated: map[tilemodel.Coord]time.Time{},
	}
}

// Wait ждёт фоновые обновления устаревших тайлов.
func (s *Service) Wait() { s.bg.Wait() }

// Get — тайл из кэша или с сервера тайлов. Тайлы максимального масштаба
// на диске не кэшируются и всегда берутся с сервера тайлов. Свежий тайл с диска отдаётся сразу;
// устаревший тоже, а перепроверяется в фоне; отсутствующий скачивается.
func (s *Service) Get(ctx context.Context, t tilemodel.Coord) (*tilemodel.Tile, error) {
	if !s.InRange(t, boundsMarginTiles) {
		return nil, domain.NewOutOfRangeError(t.String())
	}

	if t.Z == s.cfg.MaxZoom {
		return s.passThrough(ctx, t)
	}

	data, m, err := s.repo.Find(t)
	switch {
	case err == nil && s.now().Before(m.Expires):
		return &tilemodel.Tile{Data: data, Expires: m.Expires, Source: tilemodel.FromCache}, nil
	case err == nil:
		// устарел: отдаём что есть, обновляем в фоне
		if s.claimRevalidation(t) {
			s.bg.Add(1)
			go func() {
				defer s.bg.Done()
				ctx, cancel := context.WithTimeout(context.Background(), s.cfg.Timeout+5*time.Second)
				defer cancel()
				if _, err := s.fetchOnce(ctx, t); err != nil && !errors.Is(err, context.Canceled) {
					s.logger.Debug().Err(err).Str("tile", t.String()).Msg("Тайлы: фоновое обновление не удалось")
				}
			}()
		}

		return &tilemodel.Tile{Data: data, Expires: s.now().Add(tileclient.MinTTL), Source: tilemodel.FromStale}, nil
	}

	return s.fetchOnce(ctx, t)
}

// passThrough берёт тайл с сервера тайлов, ничего не сохраняя. Срок годности
// из ответа уходит в Cache-Control: повторы гасит кэш браузера.
func (s *Service) passThrough(ctx context.Context, t tilemodel.Coord) (*tilemodel.Tile, error) {
	select {
	case s.sem <- struct{}{}:
		defer func() { <-s.sem }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	resp, err := s.client.Fetch(ctx, t, nil)
	if err != nil {
		return nil, err
	}

	return &tilemodel.Tile{Data: resp.Data, Expires: resp.Meta.Expires, Source: tilemodel.FromBypass}, nil
}

func (s *Service) claimRevalidation(t tilemodel.Coord) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.now()
	if last, ok := s.revalidated[t]; ok && now.Sub(last) < revalidateCooldown {
		return false
	}
	s.revalidated[t] = now
	if len(s.revalidated) > 10000 {
		for k, v := range s.revalidated {
			if now.Sub(v) >= revalidateCooldown {
				delete(s.revalidated, k)
			}
		}
	}

	return true
}

// fetchOnce скачивает тайл; одновременные запросы одного тайла склеиваются в один.
func (s *Service) fetchOnce(ctx context.Context, t tilemodel.Coord) (*tilemodel.Tile, error) {
	s.mu.Lock()
	if cl, ok := s.inflight[t]; ok {
		s.mu.Unlock()
		select {
		case <-cl.done:
			return cl.tile, cl.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	cl := &call{done: make(chan struct{})}
	s.inflight[t] = cl
	s.mu.Unlock()

	// скачивание не прерывается уходом клиента: тайл всё равно ляжет в кэш
	fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.cfg.Timeout+5*time.Second)
	cl.tile, cl.err = s.fetch(fetchCtx, t)
	cancel()

	s.mu.Lock()
	delete(s.inflight, t)
	s.mu.Unlock()
	close(cl.done)

	return cl.tile, cl.err
}

func (s *Service) fetch(ctx context.Context, t tilemodel.Coord) (*tilemodel.Tile, error) {
	select {
	case s.sem <- struct{}{}:
		defer func() { <-s.sem }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	oldData, oldMeta, oldErr := s.repo.Find(t)
	var prev *tilemodel.Meta
	if oldErr == nil {
		prev = &oldMeta
	}

	resp, err := s.client.Fetch(ctx, t, prev)
	if err != nil {
		// при ошибке сервера отдаём устаревший тайл, если он есть
		if oldErr == nil {
			s.logger.Debug().Err(err).Str("tile", t.String()).Msg("Тайлы: сервер недоступен, отдаю устаревший тайл")

			return &tilemodel.Tile{Data: oldData, Expires: s.now().Add(tileclient.MinTTL), Source: tilemodel.FromStale}, nil
		}

		return nil, err
	}

	if resp.NotModified {
		if err := s.repo.SaveMeta(t, resp.Meta); err != nil {
			s.logger.Warn().Err(err).Str("tile", t.String()).Msg("Тайлы: не удалось обновить срок годности")
		}

		return &tilemodel.Tile{Data: oldData, Expires: resp.Meta.Expires, Source: tilemodel.FromUpstream}, nil
	}

	if err := s.repo.Save(t, resp.Data, resp.Meta); err != nil {
		// не удалось сохранить — тайл всё равно отдаём
		s.logger.Warn().Err(err).Str("tile", t.String()).Msg("Тайлы: не удалось сохранить в кэш")
	}

	return &tilemodel.Tile{Data: resp.Data, Expires: resp.Meta.Expires, Source: tilemodel.FromUpstream}, nil
}

// InRange — тайл в масштабах карты и в её границах с запасом margin тайлов.
func (s *Service) InRange(t tilemodel.Coord, margin int) bool {
	if t.Z < s.cfg.MinZoom || t.Z > s.cfg.MaxZoom {
		return false
	}
	x0, y0, x1, y1 := TileRange(s.cfg.Bounds, t.Z)
	n := 1 << t.Z

	return t.X >= max(0, x0-margin) && t.X <= min(n-1, x1+margin) &&
		t.Y >= max(0, y0-margin) && t.Y <= min(n-1, y1+margin)
}

// TileRange — тайлы масштаба z, покрывающие bbox: x0..x1, y0..y1 включительно.
func TileRange(b geo.BBox, z int) (x0, y0, x1, y1 int) {
	x0, y0 = tileXY(b.North, b.West, z)
	x1, y1 = tileXY(b.South, b.East, z)

	return x0, y0, x1, y1
}

// tileXY — тайл Web Mercator (как у Leaflet и OSM), содержащий точку.
func tileXY(lat, lon float64, z int) (int, int) {
	n := float64(int(1) << z)
	x := int(math.Floor((lon + 180) / 360 * n))
	latRad := lat * math.Pi / 180
	y := int(math.Floor((1 - math.Asinh(math.Tan(latRad))/math.Pi) / 2 * n))
	maxIdx := int(n) - 1

	return min(max(x, 0), maxIdx), min(max(y, 0), maxIdx)
}
