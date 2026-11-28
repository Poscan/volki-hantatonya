package routes

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"slices"
	"sort"
	"strings"

	"surgut-transit/internal/model"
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
func LoadGeoJSON(path string, refs []string, vehicles int) ([]*model.Route, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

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
	result := make([]*model.Route, 0, len(numbers))
	if vehicles <= 0 {
		vehicles = 3
	}
	for i, number := range numbers {
		route, err := buildGeoJSONRoute(number, groups[number], vehicles, palette[i%len(palette)])
		if err != nil {
			return nil, fmt.Errorf("routes GeoJSON: route %s: %w", number, err)
		}
		result = append(result, route)
	}
	return result, nil
}

func buildGeoJSONRoute(number string, directions []routeFeature, vehicles int, color string) (*model.Route, error) {
	first := directions[0].Properties
	route := &model.Route{ID: "portal-" + number, Number: number, Name: first.Name, Color: color, Vehicles: vehicles}
	var points []geo.Point
	distance := 0.0
	for _, direction := range directions {
		var line []geo.Point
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
		if len(points) > 0 {
			distance += geo.Distance(points[len(points)-1], line[0])
			if points[len(points)-1] == line[0] {
				points = points[:len(points)-1]
			}
		}
		forward := geo.NewPolyline(line)
		if err := appendPortalStops(route, direction.Properties.Stops, forward, distance); err != nil {
			return nil, err
		}
		points = append(points, line...)
		distance += forward.Length()

		// A route with only one published outbound line uses that line in
		// reverse for the return leg. Short terminal gaps close as given.
		if len(directions) == 1 && geo.Distance(line[0], line[len(line)-1]) > closedGapM {
			slices.Reverse(line)
			stops := slices.Clone(direction.Properties.Stops)
			slices.Reverse(stops)
			if err := appendPortalStops(route, stops, geo.NewPolyline(line), distance); err != nil {
				return nil, err
			}
			points = append(points, line[1:]...)
		}
	}
	if points[0] != points[len(points)-1] {
		points = append(points, points[0])
	}
	route.Line = geo.NewPolyline(points)
	route.SegmentSpeedMS = make([]float64, len(points)-1)
	for i := range route.SegmentSpeedMS {
		route.SegmentSpeedMS[i] = 40 / 3.6
	}
	// Remove the repeated terminal at the seam of the circuit.
	if n := len(route.Stops); n > 1 && route.Stops[0].Position == route.Stops[n-1].Position &&
		route.Length()-route.Stops[n-1].Distance+route.Stops[0].Distance <= closedGapM {
		route.Stops = route.Stops[:n-1]
	}
	return route, nil
}

func appendPortalStops(route *model.Route, stops []geoJSONStop, line geo.Polyline, offset float64) error {
	after := 0.0
	for index, station := range stops {
		point, err := routePoint(station.Coordinates)
		if err != nil {
			return err
		}
		const terminalRadiusM = 100
		switch {
		case index == 0 && geo.Distance(point, line.Points[0]) <= terminalRadiusM:
			after = 0
		case index == len(stops)-1 && geo.Distance(point, line.Points[len(line.Points)-1]) <= terminalRadiusM:
			after = line.Length()
		default:
			after = projectPortalStop(line, point, after)
		}
		distance := offset + after
		if n := len(route.Stops); n > 0 {
			previous := route.Stops[n-1]
			gap := distance - previous.Distance
			if gap <= 5 || (point == previous.Position && gap <= closedGapM) {
				continue
			}
		}
		route.Stops = append(route.Stops, model.Stop{
			ID:   fmt.Sprintf("%s-%d-%d", route.ID, station.ID, len(route.Stops)+1),
			Name: station.Name, Position: point, Distance: distance,
		})
	}
	return nil
}

func projectPortalStop(line geo.Polyline, point geo.Point, after float64) float64 {
	bestOffset, bestDistance := math.Inf(1), after
	for i := line.Segment(after); i+1 < len(line.Points); i++ {
		fraction, _, _ := toSegment(line.Points[i], line.Points[i+1], point)
		length := line.Cum[i+1] - line.Cum[i]
		fraction = math.Max(fraction, (after-line.Cum[i])/length)
		candidate := geo.Distance(point, geo.Lerp(line.Points[i], line.Points[i+1], fraction))
		if candidate < bestOffset {
			bestOffset, bestDistance = candidate, line.Cum[i]+fraction*length
		}
	}
	return bestDistance
}

func routePoint(c [2]float64) (geo.Point, error) {
	point := geo.Point{Lon: c[0], Lat: c[1]}
	if math.Abs(point.Lon) > 180 || math.Abs(point.Lat) > 90 || point == (geo.Point{}) {
		return geo.Point{}, fmt.Errorf("invalid coordinate %v", c)
	}
	return point, nil
}
