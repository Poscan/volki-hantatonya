package app

import (
	"fmt"
	"time"

	"surgut-transit/internal/service/egts"
	"surgut-transit/internal/service/simulator"
	"surgut-transit/internal/service/trackmatch"
	"surgut-transit/internal/service/traffic"
	"surgut-transit/pkg/config"
	"surgut-transit/pkg/geo"
	"surgut-transit/pkg/grpc/server"
	"surgut-transit/pkg/logger"
	"surgut-transit/pkg/osm"
)

// Config — конфиг сервиса.
type Config struct {
	// Env — окружение (dev / prod); в prod Swagger не публикуется
	Env           string           `yaml:"env"`
	Server        server.Config    `yaml:"server"`
	OSM           osm.Config       `yaml:"osm"`
	Routes        RoutesConfig     `yaml:"routes"`
	Simulation    simulator.Config `yaml:"simulation"`
	Traffic       traffic.Config   `yaml:"traffic"`
	EGTS          egts.Config      `yaml:"egts"`
	Logger        logger.Config    `yaml:"logger"`
	RunHistoryDir string           `yaml:"run_history_dir"`

	OSRM trackmatch.Config `yaml:"osrm"`
}

// Источники маршрутов.
const (
	// RoutesOSM — реальные автобусные маршруты OSM (relation route=bus)
	RoutesOSM = "osm"
	// RoutesSeed — синтетические кольца из встроенного сида
	RoutesSeed = "seed"
)

// RoutesConfig — откуда брать маршруты.
type RoutesConfig struct {
	// Source — osm или seed; при osm и пустом OSM берётся seed
	Source string `yaml:"source"`
	// Refs — номера маршрутов; пусто — все
	Refs []string `yaml:"refs"`
	// VehiclesPerRoute — автобусов на маршрут OSM или GeoJSON
	VehiclesPerRoute  int    `yaml:"vehicles_per_route"`
	AdditionalGeoJSON string `yaml:"additional_geojson"`
}

// LoadConfig читает конфиг из YAML-файла path.
func LoadConfig(path string) (*Config, error) {
	cfg := &Config{
		Env:    "dev",
		Server: server.Config{Port: 8080},
		OSM: osm.Config{
			OverpassURLs: []string{
				"https://maps.mail.ru/osm/tools/overpass/api/interpreter",
				"https://overpass-api.de/api/interpreter",
			},
			// Сургут
			BBox:      geo.BBox{South: 61.225, West: 73.28, North: 61.305, East: 73.56},
			CachePath: "data/surgut-roads.osm.bin",
			Timeout:   180 * time.Second,
			Attempts:  3,
		},
		Routes:     RoutesConfig{Source: RoutesOSM, VehiclesPerRoute: 3},
		Simulation: simulator.Config{Tick: time.Second, SpeedFactor: 1},
		EGTS:       egts.DefaultConfig(),
		Traffic:    traffic.Config{Influence: 1},
		Logger:     logger.Config{Level: "info", Format: "json"},
	}

	if err := config.Load(path, cfg); err != nil {
		return nil, err
	}

	if cfg.Server.Port <= 0 {
		return nil, fmt.Errorf("server.port must be positive, got %d", cfg.Server.Port)
	}
	if cfg.Routes.Source != RoutesOSM && cfg.Routes.Source != RoutesSeed {
		return nil, fmt.Errorf("routes.source must be %q or %q, got %q", RoutesOSM, RoutesSeed, cfg.Routes.Source)
	}
	if err := cfg.OSM.Validate(); err != nil {
		return nil, err
	}

	if cfg.Simulation.StartAt != "" {
		if _, err := time.Parse(time.RFC3339Nano, cfg.Simulation.StartAt); err != nil {
			return nil, fmt.Errorf("simulation.start_at: %w", err)
		}
	}
	if err := cfg.Traffic.Validate(); err != nil {
		return nil, err
	}
	if err := cfg.EGTS.Validate(); err != nil {
		return nil, err
	}

	return cfg, nil
}
