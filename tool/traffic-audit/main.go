// Command traffic-audit checks bindings and compares a route using a local OSM cache.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/rs/zerolog"

	"surgut-transit/internal/algo/roadnet"
	"surgut-transit/internal/client/osm"
	routemodel "surgut-transit/internal/model/route"
	routerepo "surgut-transit/internal/repository/route"
	routesvc "surgut-transit/internal/service/route"
	"surgut-transit/internal/service/simulator"
	"surgut-transit/internal/service/traffic"
	"surgut-transit/pkg/geo"
)

type scenario struct {
	Start                 string `json:"start"`
	WithoutTrafficSeconds int    `json:"without_traffic_s"`
	ConfirmedOnlySeconds  int    `json:"confirmed_only_s"`
	WithFallbackSeconds   int    `json:"with_fallback_s"`
}

func main() {
	cache := flag.String("cache", "data/surgut-roads.osm.bin", "local OSM snapshot")
	profiles := flag.String("profiles", "configs/traffic/surgut-profiles.json", "profile dataset")
	bindings := flag.String("bindings", "configs/traffic/surgut-bindings.json", "approved directed edge assignments")
	ref := flag.String("route", "", "OSM route number for the three-scenario comparison")
	flag.Parse()
	if err := audit(*cache, *profiles, *bindings, *ref); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func audit(cache, profiles, bindings, ref string) error {
	data, err := osm.ReadCache(cache)
	if err != nil {
		return err
	}
	bbox := geo.BBox{South: 61.225, West: 73.28, North: 61.305, East: 73.56}
	graph, err := roadnet.Build(data, bbox)
	if err != nil {
		return err
	}
	cfg := traffic.Config{Enabled: true, Influence: 1, ProfilesPath: profiles, BindingsPath: bindings}
	catalog, approved, err := traffic.LoadFiles(cfg, graph)
	if err != nil {
		return err
	}
	result := struct {
		OSMTimestamp      string              `json:"osm_timestamp"`
		Profiles          int                 `json:"profiles"`
		BoundProfiles     int                 `json:"bound_profiles"`
		ApprovedEdges     int                 `json:"approved_edges"`
		Unresolved        []traffic.Candidate `json:"unresolved"`
		Route             string              `json:"route,omitempty"`
		RouteLengthM      float64             `json:"route_length_m,omitempty"`
		ModeledRouteEdges int                 `json:"modeled_route_edges,omitempty"`
		Scenarios         []scenario          `json:"scenarios,omitempty"`
	}{OSMTimestamp: data.Timestamp, Profiles: len(catalog.Profiles), ApprovedEdges: len(approved)}
	result.Unresolved = traffic.Candidates(catalog, graph, approved)
	result.BoundProfiles = result.Profiles - len(result.Unresolved)
	if ref != "" {
		log := zerolog.Nop()
		options := routesvc.OSMOptions{Refs: []string{ref}, VehiclesPerRoute: 1}
		built := routesvc.BuildFromOSM(graph, data.Routes, data.Stops, options, routesvc.DefaultOptions(), &log)
		if len(built) != 1 {
			return fmt.Errorf("OSM route %q is unavailable", ref)
		}
		route := built[0]
		result.Route, result.RouteLengthM = route.Number, route.Length()
		confirmed := traffic.NewNetwork(cfg, catalog, approved, built)
		cfg.SyntheticFallback = true
		fallback := traffic.NewNetwork(cfg, catalog, approved, built)
		result.ModeledRouteEdges = len(fallback.Layer().Edges)
		for _, hour := range []string{"03", "08", "18"} {
			start := "2026-11-23T" + hour + ":00:00+05:00"
			values := make([]int, 0, 3)
			for _, network := range []*traffic.Network{nil, confirmed, fallback} {
				seconds, err := lapTime(route, start, network, &log)
				if err != nil {
					return err
				}
				values = append(values, seconds)
			}
			result.Scenarios = append(result.Scenarios, scenario{start, values[0], values[1], values[2]})
		}
	}
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(result)
}

func lapTime(route *routemodel.Route, start string, network *traffic.Network, log *zerolog.Logger) (int, error) {
	repo := routerepo.NewMemoryRepository()
	repo.Save(route)
	sim := simulator.New(simulator.Config{
		StartAt: start, Seed: 42, MaxSpeedKMH: 60, DwellMin: 15 * time.Second, DwellMax: 15 * time.Second, Traffic: network,
	}, repo, "86", log)
	for second := 1; second <= 4*3600; second++ {
		if sim.Advance(time.Second).Vehicles[0].Laps > 0 {
			return second, nil
		}
	}
	return 0, fmt.Errorf("route %s did not finish within 4 simulated hours", route.Number)
}
