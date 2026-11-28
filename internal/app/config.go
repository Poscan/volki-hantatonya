package app

import (
	"fmt"
	"time"

	"surgut-transit/internal/client/egts"
	"surgut-transit/internal/client/osm"
	routesvc "surgut-transit/internal/service/route"
	"surgut-transit/internal/service/simulator"
	tilesvc "surgut-transit/internal/service/tile"
	"surgut-transit/internal/service/traffic"
	tripsvc "surgut-transit/internal/service/trip"
	"surgut-transit/pkg/config"
	"surgut-transit/pkg/geo"
	"surgut-transit/pkg/grpc/server"
	"surgut-transit/pkg/logger"
)

// Config — конфиг сервиса.
type Config struct {
	// Env — окружение (dev / prod); в prod Swagger не публикуется
	Env        string           `yaml:"env"`
	Server     server.Config    `yaml:"server"`
	OSM        osm.Config       `yaml:"osm"`
	Routes     routesvc.Config  `yaml:"routes"`
	Simulation simulator.Config `yaml:"simulation"`
	Traffic    traffic.Config   `yaml:"traffic"`
	EGTS       egts.Config      `yaml:"egts"`
	Analytics  tripsvc.Config   `yaml:"analytics"`
	Logger     logger.Config    `yaml:"logger"`
	// Tiles — кэш тайлов карты на диске сервера
	Tiles tilesvc.Config `yaml:"tiles"`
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
		Routes:     routesvc.Config{Source: routesvc.SourceOSM, VehiclesPerRoute: 3, AllowedHighways: routesvc.MainHighways()},
		Simulation: simulator.Config{Tick: time.Second, SpeedFactor: 1},
		EGTS:       egts.DefaultConfig(),
		Analytics:  tripsvc.DefaultConfig(),
		Traffic:    traffic.Config{Influence: 1},
		Logger:     logger.Config{Level: "info", Format: "json"},
		Tiles:      tilesvc.DefaultConfig(),
	}

	if err := config.Load(path, cfg); err != nil {
		return nil, err
	}

	if cfg.Server.Port <= 0 {
		return nil, fmt.Errorf("server.port must be positive, got %d", cfg.Server.Port)
	}
	if err := cfg.Routes.Validate(); err != nil {
		return nil, err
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
	if err := cfg.Analytics.Validate(); err != nil {
		return nil, err
	}
	if err := cfg.Tiles.Validate(); err != nil {
		return nil, err
	}

	return cfg, nil
}
