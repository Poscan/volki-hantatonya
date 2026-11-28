package route

import (
	"github.com/rs/zerolog"

	"encoding/json"
	"fmt"
	"math"
	"os"
	"slices"
	"sort"
	"strings"
	"surgut-transit/internal/algo/roadnet"
	"surgut-transit/internal/client/osm"

	routemodel "surgut-transit/internal/model/route"
	"surgut-transit/pkg/geo"
)

type routeFeature struct {
	Type       string
	Properties struct {
		Number string
		Name   string
		Stops  []geoJSONStop
	}
	Geometry struct {
		Type        string
		Coordinates [][2]float64
	}
}

type geoJSONStop struct {
	ID          int64
	Name        string
	Coordinates [2]float64
}

// LoadGeoJSON adds one circuit per route number from the exported LineStrings.
// LoadGeoJSON — маршруты перевозчика из GeoJSON, проложенные по графу улиц:
// опорные точки линий привязываются к разрешённым дорогам, участки вне них
// обходятся кратчайшим путём. Остановки — из того же файла, стоящие у нового
// пути. Маршрут, который по графу не построить, пропускается.
func LoadGeoJSON(g *roadnet.Graph, path string, refs []string, vehicles int, opts Options, logger *zerolog.Logger) ([]*routemodel.Route, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()

	var dataset struct {
		Type     string
		Features []routeFeature
	}
	if err := json.NewDecoder(file).Decode(&dataset); err != nil {
		return nil, fmt.Errorf("decode routes GeoJSON: %w", err)
	}
	if dataset.Type != "FeatureCollection" {
		return nil, fmt.Errorf("routes GeoJSON: expected a FeatureCollection")
	}

	groups := map[string][]routeFeature{}
	numbers := []string{}
	for _, feature := range dataset.Features {
		number := strings.TrimSpace(feature.Properties.Number)
		if len(refs) > 0 && !slices.ContainsFunc(refs, func(ref string) bool {
			return strings.EqualFold(strings.TrimSpace(ref), number)
		}) {
			continue
		}
		if number == "" || feature.Type != "Feature" || feature.Geometry.Type != "LineString" || len(feature.Geometry.Coordinates) < 2 {
			return nil, fmt.Errorf("routes GeoJSON: invalid LineString for route %q", number)
		}
		if _, exists := groups[number]; !exists {
			numbers = append(numbers, number)
		}
		groups[number] = append(groups[number], feature)
	}
	sort.SliceStable(numbers, func(i, j int) bool { return refLess(numbers[i], numbers[j]) })

	if vehicles <= 0 {
		vehicles = 3
	}
	result := make([]*routemodel.Route, 0, len(numbers))
	for i, number := range numbers {
		route, err := buildGeoJSONRoute(g, number, groups[number], opts)
		if err != nil {
			logger.Warn().Err(err).Str("code", "geojson_route_skipped").Str("route", number).
				Msg("Маршрут перевозчика: не проложить по разрешённым дорогам, пропущен")

			continue
		}
		route.Color = palette[i%len(palette)]
		route.Vehicles = vehicles
		result = append(result, route)
	}

	return result, nil
}

func buildGeoJSONRoute(g *roadnet.Graph, number string, directions []routeFeature, opts Options) (*routemodel.Route, error) {
	var pieces [][]geo.Point
	var stops []osm.Stop
	for _, direction := range directions {
		line := make([]geo.Point, 0, len(direction.Geometry.Coordinates))
		for _, c := range direction.Geometry.Coordinates {
			point, err := routePoint(c)
			if err != nil {
				return nil, err
			}
			if len(line) == 0 || line[len(line)-1] != point {
				line = append(line, point)
			}
		}
		if len(line) < 2 {
			return nil, fmt.Errorf("direction has fewer than two distinct points")
		}
		pieces = append(pieces, line)

		for _, station := range direction.Properties.Stops {
			point, err := routePoint(station.Coordinates)
			if err != nil {
				return nil, err
			}
			stops = append(stops, osm.Stop{
				ID: int64(station.ID), Lat: point.Lat, Lon: point.Lon, Name: station.Name, Kind: osm.StopPlatform,
			})
		}
	}
	// опубликовано одно направление: обратно — по той же линии
	if len(pieces) == 1 && !isClosed(pieces) {
		pieces = append(pieces, reversed(pieces)...)
	}

	route, err := routeAlong(g, pieces)
	if err != nil {
		return nil, err
	}
	route.ID = "portal-" + number
	route.Number = number
	route.Name = directions[0].Properties.Name
	route.Stops = matchStops(route, stops, opts)
	if len(route.Stops) < minRouteStops {
		return nil, fmt.Errorf("на разрешённых дорогах только %d остановок", len(route.Stops))
	}

	return route, nil
}

// PortalStops — координаты остановок из GeoJSON перевозчика: к ним нужен подъезд.
func PortalStops(path string) ([]geo.Point, error) {
	if path == "" {
		return nil, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var dataset struct{ Features []routeFeature }
	if err := json.Unmarshal(raw, &dataset); err != nil {
		return nil, fmt.Errorf("decode routes GeoJSON: %w", err)
	}

	var points []geo.Point
	for _, feature := range dataset.Features {
		for _, station := range feature.Properties.Stops {
			point, err := routePoint(station.Coordinates)
			if err != nil {
				return nil, err
			}
			points = append(points, point)
		}
	}

	return points, nil
}

func routePoint(c [2]float64) (geo.Point, error) {
	point := geo.Point{Lon: c[0], Lat: c[1]}
	if math.Abs(point.Lon) > 180 || math.Abs(point.Lat) > 90 || point == (geo.Point{}) {
		return geo.Point{}, fmt.Errorf("invalid coordinate %v", c)
	}

	return point, nil
}
