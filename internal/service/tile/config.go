// Package tile — кэш растровых тайлов карты на диске сервера.
//
// Фронт запрашивает тайлы у бэкенда (/tiles/{z}/{x}/{y}.png). Бэкенд
// отдаёт файл из каталога кэша, а если его нет — скачивает из upstream
// (по умолчанию tile.openstreetmap.org), сохраняет и отдаёт. Срок годности
// берётся из заголовков кэширования upstream; устаревший тайл отдаётся
// сразу и перепроверяется в фоне условным запросом.
//
// Для источников, разрешающих предзагрузку, кэш можно прогреть при старте.
// Публичный tile.openstreetmap.org обслуживается по запросу.
package tile

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"surgut-transit/pkg/geo"
)

const (
	// DefaultUpstream — стандартный слой OpenStreetMap
	DefaultUpstream     = "https://tile.openstreetmap.org/{z}/{x}/{y}.png"
	defaultPrefetchRate = 2.0
	// osmMaxConcurrent — OSMF просит не больше двух соединений с одного клиента
	osmMaxConcurrent = 2
	// boundsMarginTiles — тайлов вокруг границ, которые ещё отдаются: Leaflet
	// подгружает буфер за краем видимой области
	boundsMarginTiles = 2
)

// Config — источник, каталог кэша и область карты. Границы и масштабы
// совпадают с ограничениями карты фронта (web/shared/leaflet-map.js).
type Config struct {
	// Upstream — шаблон URL тайла с {z}, {x}, {y}
	Upstream string `yaml:"upstream"`
	// CacheDir — каталог кэша: {cache_dir}/{z}/{x}/{y}.png
	CacheDir string `yaml:"cache_dir"`
	// Bounds — область карты; тайлы вне неё (с запасом в 2 тайла) не отдаются
	Bounds geo.BBox `yaml:"bounds"`
	// MinZoom, MaxZoom — масштабы, которые отдаются фронту
	MinZoom int `yaml:"min_zoom"`
	MaxZoom int `yaml:"max_zoom"`
	// UserAgent — как представляться upstream; OSMF просит указать приложение и контакт
	UserAgent string `yaml:"user_agent"`
	// MaxConcurrent — одновременных запросов к upstream
	MaxConcurrent int `yaml:"max_concurrent"`
	// Timeout — таймаут одного запроса к upstream
	Timeout  time.Duration  `yaml:"timeout"`
	Prefetch PrefetchConfig `yaml:"prefetch"`
}

// PrefetchConfig — прогрев кэша при старте.
type PrefetchConfig struct {
	Enabled bool `yaml:"enabled"`
	// MaxZoom — до какого масштаба прогревать (от MinZoom)
	MaxZoom int `yaml:"max_zoom"`
	// RatePerSec — запросов к upstream в секунду
	RatePerSec float64 `yaml:"rate_per_sec"`
}

// DefaultConfig — OSM, границы и масштабы карты фронта.
func DefaultConfig() Config {
	return Config{
		Upstream:      DefaultUpstream,
		CacheDir:      "data/tiles",
		Bounds:        geo.BBox{South: 61.17, West: 73.14, North: 61.37, East: 73.66},
		MinZoom:       12,
		MaxZoom:       16,
		UserAgent:     "surgut-transit-simulator/0.1",
		MaxConcurrent: osmMaxConcurrent,
		Timeout:       20 * time.Second,
		Prefetch:      PrefetchConfig{Enabled: true, MaxZoom: 16, RatePerSec: defaultPrefetchRate},
	}
}

func (c Config) Validate() error {
	if c.CacheDir == "" {
		return errors.New("tiles.cache_dir is required")
	}
	if !c.Bounds.Valid() {
		return fmt.Errorf("tiles.bounds is invalid: %+v", c.Bounds)
	}
	if c.MinZoom < 0 || c.MaxZoom > 20 || c.MinZoom > c.MaxZoom {
		return fmt.Errorf("tiles: zoom range %d..%d is invalid", c.MinZoom, c.MaxZoom)
	}
	u, err := url.Parse(strings.NewReplacer("{z}", "0", "{x}", "0", "{y}", "0").Replace(c.Upstream))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("tiles.upstream is not an http(s) URL: %q", c.Upstream)
	}
	for _, p := range []string{"{z}", "{x}", "{y}"} {
		if !strings.Contains(c.Upstream, p) {
			return fmt.Errorf("tiles.upstream has no %s placeholder", p)
		}
	}

	return nil
}

// isOSMF — тайлы с серверов OpenStreetMap Foundation: к ним действуют правила
// https://operations.osmfoundation.org/policies/tiles/
func (c Config) isOSMF() bool {
	u, err := url.Parse(strings.NewReplacer("{z}", "0", "{x}", "0", "{y}", "0").Replace(c.Upstream))
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())

	return host == "tile.openstreetmap.org" || strings.HasSuffix(host, ".tile.openstreetmap.org")
}

// Effective — конфиг с ограничениями правил OSMF и значениями по умолчанию.
// clamped — что пришлось урезать (для лога).
func (c Config) Effective() (Config, []string) {
	var clamped []string
	if c.MaxConcurrent <= 0 {
		c.MaxConcurrent = osmMaxConcurrent
	}
	if c.Timeout <= 0 {
		c.Timeout = 20 * time.Second
	}
	if c.Prefetch.RatePerSec <= 0 {
		c.Prefetch.RatePerSec = defaultPrefetchRate
	}
	if c.Prefetch.MaxZoom > c.MaxZoom {
		c.Prefetch.MaxZoom = c.MaxZoom
	}
	if c.isOSMF() {
		if c.MaxConcurrent > osmMaxConcurrent {
			c.MaxConcurrent = osmMaxConcurrent
			clamped = append(clamped, fmt.Sprintf("max_concurrent → %d", osmMaxConcurrent))
		}
		if c.Prefetch.Enabled {
			c.Prefetch.Enabled = false
			clamped = append(clamped, "prefetch.enabled → false")
		}
	}

	return c, clamped
}
