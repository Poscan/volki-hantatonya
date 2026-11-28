package tile

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/rs/zerolog"

	tileclient "surgut-transit/internal/client/tile"
	tiledomain "surgut-transit/internal/error/tile/domain"
	tilemodel "surgut-transit/internal/model/tile"
	tilerepo "surgut-transit/internal/repository/tile"
	"surgut-transit/pkg/geo"
)

func TestPrefetchAndCacheMaxZoom(t *testing.T) {
	var requests atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("tile fixture"))
	}))
	defer upstream.Close()

	cfg := DefaultConfig()
	cfg.Upstream = upstream.URL + "/{z}/{x}/{y}.png"
	cfg.Bounds = geo.BBox{South: 61.253999, West: 73.395999, North: 61.254001, East: 73.396001}
	cfg.MinZoom = cfg.MaxZoom
	cfg.Prefetch.RatePerSec = 1000
	cfg, _ = cfg.Effective()

	repo, err := tilerepo.NewDiskRepository(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	logger := zerolog.Nop()
	svc := NewService(cfg, tileclient.NewClient(cfg.Upstream, cfg.UserAgent, cfg.Timeout), repo, &logger)

	if stats := svc.Prefetch(t.Context()); stats.Total != 1 || stats.Fetched != 1 {
		t.Fatalf("prefetch at z16: %+v", stats)
	}
	x, y, _, _ := TileRange(cfg.Bounds, 16)
	result, err := svc.Get(t.Context(), tilemodel.Coord{Z: 16, X: x, Y: y})
	if err != nil {
		t.Fatal(err)
	}
	if result.Source != tilemodel.FromCache {
		t.Fatalf("z16 source = %q, want cache hit", result.Source)
	}

	x, y, _, _ = TileRange(cfg.Bounds, 17)
	var outOfRange *tiledomain.OutOfRangeError
	if _, err := svc.Get(t.Context(), tilemodel.Coord{Z: 17, X: x, Y: y}); !errors.As(err, &outOfRange) {
		t.Fatalf("z17 error = %v, want out of range", err)
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("upstream requests = %d, want 1", got)
	}
}

func TestPublicOSMPrefetchIsDisabled(t *testing.T) {
	cfg, _ := DefaultConfig().Effective()
	if cfg.Prefetch.Enabled {
		t.Fatal("public OpenStreetMap tiles must be fetched on demand")
	}
}
