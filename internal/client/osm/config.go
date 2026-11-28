package osm

import (
	"errors"
	"fmt"
	"time"

	"surgut-transit/pkg/geo"
)

// DefaultHighways — классы дорог OSM, загружаемые для построения графов.
var DefaultHighways = []string{
	"motorway", "motorway_link", "trunk", "trunk_link",
	"primary", "primary_link", "secondary", "secondary_link",
	"tertiary", "tertiary_link", "unclassified", "residential",
	"living_street", "busway", "service", "pedestrian", "track",
}

// Config — откуда и что выгружать.
type Config struct {
	// OverpassURLs — адреса Overpass API; при ошибке пробуется следующий
	OverpassURLs []string `yaml:"overpass_urls"`
	// BBox — область выгрузки
	BBox geo.BBox `yaml:"bbox"`
	// CachePath — бинарный файл кэша; пусто — без кэша
	CachePath string `yaml:"cache_path"`
	// Timeout — таймаут запроса к Overpass
	Timeout time.Duration `yaml:"timeout"`
	// Attempts — сколько раз обойти список зеркал; 0 — 3
	Attempts int `yaml:"attempts"`
	// Highways — классы дорог; пусто — DefaultHighways
	Highways []string `yaml:"highways"`
}

func (c Config) Validate() error {
	if !c.BBox.Valid() {
		return fmt.Errorf("osm.bbox is invalid: %+v", c.BBox)
	}
	if len(c.OverpassURLs) == 0 && c.CachePath == "" {
		return errors.New("osm: overpass_urls or cache_path is required")
	}

	return nil
}
