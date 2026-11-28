// Package routes строит маршруты по реальной дорожной сети: путевые точки
// привязываются к узлам графа, между ними — кратчайший путь по улицам,
// на пути отмечаются реальные автобусные остановки из OSM.
package route

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/rs/zerolog"

	"surgut-transit/internal/algo/roadnet"
	"surgut-transit/internal/client/osm"
	routemodel "surgut-transit/internal/model/route"
	"surgut-transit/pkg/geo"
)

// Options — правила привязки остановок к маршруту.
type Options struct {
	// MaxStopOffsetM — остановка OSM дальше этого от линии маршрута к нему не относится
	MaxStopOffsetM float64
	// OnRoadOffsetM — ближе этого остановка считается стоящей на самой дороге
	// (сторона не проверяется)
	OnRoadOffsetM float64
	// MinStopGapM — остановки ближе этого по пробегу считаются одной
	// (платформа и stop_position одной остановки, две платформы рядом)
	MinStopGapM float64
	// MaxSnapM — путевая точка дальше этого от дорог — ошибка в данных
	MaxSnapM float64
}

func DefaultOptions() Options {
	return Options{MaxStopOffsetM: 35, OnRoadOffsetM: 3, MinStopGapM: 120, MaxSnapM: 1500}
}

// Build — кольцевой маршрут по путевым точкам seed с реальными остановками stops.
func Build(g *roadnet.Graph, seed routemodel.RouteSeed, stops []osm.Stop, opts Options, logger *zerolog.Logger) (*routemodel.Route, error) {
	waypoints := seed.Points()
	nodes := make([]int32, 0, len(waypoints))
	for i, wp := range waypoints {
		node, dist := g.Nearest(wp)
		if node < 0 || dist > opts.MaxSnapM {
			return nil, fmt.Errorf("route %s: waypoint %d (%.5f, %.5f) is %.0f m from the nearest road", seed.ID, i, wp.Lat, wp.Lon, dist)
		}
		if dist > 300 {
			logger.Warn().
				Str("code", "route_waypoint_far").
				Str("route", seed.ID).
				Int("waypoint", i).
				Float64("snap_m", dist).
				Msg("Маршрут: путевая точка далеко от дороги")
		}
		// соседние точки, привязанные к одному узлу, — одна точка
		if len(nodes) == 0 || nodes[len(nodes)-1] != node {
			nodes = append(nodes, node)
		}
	}
	if len(nodes) > 1 && nodes[0] == nodes[len(nodes)-1] {
		nodes = nodes[:len(nodes)-1]
	}
	if len(nodes) < 2 {
		return nil, fmt.Errorf("route %s: waypoints collapse to a single road node", seed.ID)
	}

	path, err := assembleRing(g, nodes, false)
	if err != nil {
		return nil, fmt.Errorf("route %s: %w", seed.ID, err)
	}

	route := &routemodel.Route{
		ID:             seed.ID,
		Number:         seed.Number,
		Color:          seed.Color,
		Line:           geo.NewPolyline(path.points),
		SegmentSpeedMS: path.speeds,
		SegmentStreet:  path.streets,
		SegmentRoads:   path.roads,
		Vehicles:       seed.Vehicles,
	}
	route.Stops = matchStops(route, stops, opts)
	route.Name = routeName(route)
	if len(route.Stops) == 0 {
		logger.Warn().Str("code", "route_no_stops").Str("route", seed.ID).
			Msg("Маршрут: на пути нет ни одной остановки OSM")
	}

	return route, nil
}

// streetAt — название улицы, ближайшей по пробегу к d (не дальше 300 м);
// у части отрезков OSM названия нет.
func streetAt(r *routemodel.Route, d float64) string {
	best, bestGap := "", 300.0
	for j, name := range r.SegmentStreet {
		if name == "" {
			continue
		}
		mid := (r.Line.Cum[j] + r.Line.Cum[j+1]) / 2
		if gap := absf(mid - d); gap < bestGap {
			best, bestGap = name, gap
		}
	}

	return best
}

// routeName — «первая остановка — самая дальняя от неё остановка».
func routeName(r *routemodel.Route) string {
	if len(r.Stops) == 0 {
		return "Маршрут " + r.Number
	}
	first := r.Stops[0]
	far := first
	farD := 0.0
	for _, s := range r.Stops {
		if d := geo.Distance(first.Position, s.Position); d > farD {
			far, farD = s, d
		}
	}

	return shortName(first.Name) + " — " + shortName(far.Name)
}

// shortName убирает суффикс «, 2» у повторяющихся названий.
func shortName(name string) string {
	if i := strings.LastIndex(name, ", "); i > 0 {
		if _, err := strconv.Atoi(name[i+2:]); err == nil {
			return name[:i]
		}
	}

	return name
}

func absf(x float64) float64 {
	if x < 0 {
		return -x
	}

	return x
}
