package route

import (
	"fmt"
	"strings"

	"github.com/rs/zerolog"

	"surgut-transit/internal/algo/roadnet"
	"surgut-transit/internal/client/osm"
	routemodel "surgut-transit/internal/model/route"
)

// Источники маршрутов.
const (
	// SourceOSM — реальные автобусные маршруты OSM (relation route=bus)
	SourceOSM = "osm"
	// SourceSeed — синтетические кольца из встроенного сида
	SourceSeed = "seed"
)

// Config — откуда брать маршруты.
type Config struct {
	// Source — osm или seed; при osm и пустом OSM берётся seed
	Source string `yaml:"source"`
	// Refs — номера маршрутов; пусто — все
	Refs []string `yaml:"refs"`
	// VehiclesPerRoute — автобусов на маршрут OSM или GeoJSON
	VehiclesPerRoute int `yaml:"vehicles_per_route"`
	// AdditionalGeoJSON — маршруты, которых нет в OSM (портал перевозчика)
	AdditionalGeoJSON string `yaml:"additional_geojson"`
	// AllowedHighways — классы дорог OSM, по которым разрешено движение
	// маршрутов и рейсов; пусто — по всем
	AllowedHighways []string `yaml:"allowed_highways"`
}

// MainHighways — городские дороги без дворов и местных проездов: запрещены
// residential, living_street, service, unclassified, track и pedestrian.
func MainHighways() []string {
	return []string{
		"motorway", "motorway_link", "trunk", "trunk_link", "primary", "primary_link",
		"secondary", "secondary_link", "tertiary", "tertiary_link", "busway",
	}
}

func (c Config) Validate() error {
	if c.Source != SourceOSM && c.Source != SourceSeed {
		return fmt.Errorf("routes.source must be %q or %q, got %q", SourceOSM, SourceSeed, c.Source)
	}

	return nil
}

// BuildCatalog — маршруты для эмуляции: из OSM (или из сида, если в OSM их
// нет), плюс маршруты из GeoJSON, которых нет среди них; на каждом отмечены
// светофоры.
func BuildCatalog(cfg Config, graph *roadnet.Graph, data *osm.Data, seed []routemodel.RouteSeed, signals *SignalMatcher, logger *zerolog.Logger) ([]*routemodel.Route, error) {
	built, err := baseRoutes(cfg, graph, data, seed, logger)
	if err != nil {
		return nil, err
	}
	for _, route := range built {
		signals.Match(route, false)
	}

	if cfg.AdditionalGeoJSON == "" {
		return built, nil
	}
	additional, err := LoadGeoJSON(graph, cfg.AdditionalGeoJSON, cfg.Refs, cfg.VehiclesPerRoute, DefaultOptions(), logger)
	if err != nil {
		return nil, fmt.Errorf("additional routes: %w", err)
	}
	known := make(map[string]bool, len(built))
	for _, route := range built {
		known[strings.ToUpper(route.Number)] = true
	}
	for _, route := range additional {
		number := strings.ToUpper(route.Number)
		if !known[number] {
			signals.Match(route, false)
			built = append(built, route)
			known[number] = true
		}
	}

	return built, nil
}

// baseRoutes — маршруты по источнику из конфига: реальные из OSM или
// синтетические из сида. Если в OSM для bbox маршрутов нет, берётся сид.
func baseRoutes(cfg Config, graph *roadnet.Graph, data *osm.Data, seed []routemodel.RouteSeed, logger *zerolog.Logger) ([]*routemodel.Route, error) {
	opts := DefaultOptions()
	if cfg.Source != SourceSeed {
		built := BuildFromOSM(graph, data.Routes, data.Stops,
			OSMOptions{Refs: cfg.Refs, VehiclesPerRoute: cfg.VehiclesPerRoute}, opts, logger)
		if len(built) > 0 {
			logger.Info().Str("code", "routes_from_osm").Int("osm_relations", len(data.Routes)).Int("routes", len(built)).
				Msg("Маршруты взяты из OSM")

			return built, nil
		}
		logger.Warn().Str("code", "routes_osm_empty").Int("osm_relations", len(data.Routes)).
			Msg("В OSM нет автобусных маршрутов для этой области, беру маршруты из сида")
	}

	built := make([]*routemodel.Route, 0, len(seed))
	for _, rs := range seed {
		route, err := Build(graph, rs, data.Stops, opts, logger)
		if err != nil {
			return nil, err
		}
		built = append(built, route)
	}

	return built, nil
}
