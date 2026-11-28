// Package boot поднимает инфраструктуру сервиса: логгер, дорожную сеть OSM
// и графы улиц, на которых строятся маршруты и рейсы.
package boot

import (
	"context"
	"fmt"
	"time"

	"github.com/rs/zerolog"

	"surgut-transit/internal/algo/roadnet"
	"surgut-transit/internal/client/osm"
	roadmodel "surgut-transit/internal/model/road"
	"surgut-transit/pkg/geo"
	"surgut-transit/pkg/logger"
)

// Components — инфраструктура, общая для сервисов.
type Components struct {
	Logger *zerolog.Logger
	// OSM — дорожная сеть, остановки, маршруты, светофоры и запреты поворотов
	OSM *osm.Data
	// Graph — граф улиц для маршрутов эмуляции
	Graph *roadnet.Graph
	// BusGraph — граф улиц с запретами поворотов для планирования рейсов
	BusGraph *roadnet.Graph
	// Signals — светофоры в области карты
	Signals []osm.Node
	// Network — сведения о дорожной сети для API
	Network roadmodel.Network
}

// Configure — логгер и дорожная сеть: из кэша или из Overpass. Графы улиц
// строятся только по дорогам классов highways (пусто — по всем).
func Configure(ctx context.Context, logCfg logger.Config, osmCfg osm.Config, highways []string, portalStops []geo.Point, name string) (*Components, error) {
	log := logger.New(logCfg, name)

	data, err := osm.NewClient(osmCfg, log).GetRoadNetwork(ctx)
	if err != nil {
		return nil, err
	}

	stops := append([]geo.Point{}, portalStops...)
	for _, stop := range data.Stops {
		stops = append(stops, geo.Point{Lat: stop.Lat, Lon: stop.Lon})
	}
	roads := roadnet.OnlyHighways(data, highways, stops)
	log.Info().
		Str("code", "roadnet_highways").
		Strs("allowed", highways).
		Int("ways", len(roads.Ways)).
		Int("ways_total", len(data.Ways)).
		Msg("Маршруты строятся только по разрешённым классам дорог")

	started := time.Now()
	graph, err := roadnet.Build(roads, osmCfg.BBox)
	if err != nil {
		return nil, err
	}
	log.Info().
		Str("code", "roadnet_built").
		Int("nodes", graph.Nodes()).
		Int("edges", graph.Edges()).
		Int("osm_stops", len(data.Stops)).
		Dur("took", time.Since(started)).
		Msg("Дорожный граф построен")

	busGraph, err := roadnet.BuildBus(roads, osmCfg.BBox)
	if err != nil {
		return nil, fmt.Errorf("build public transport road graph: %w", err)
	}
	log.Info().
		Int("nodes", busGraph.Nodes()).
		Int("edges", busGraph.Edges()).
		Bool("turn_restrictions_loaded", data.TurnRestrictionsLoaded).
		Int("bus_turn_restrictions", busGraph.TurnRestrictionCount()).
		Msg("Граф дорог для общественного транспорта")

	signals := make([]osm.Node, 0, len(data.TrafficSignals))
	if data.TrafficSignalsLoaded {
		for _, signal := range data.TrafficSignals {
			if osmCfg.BBox.Contains(geo.Point{Lat: signal.Lat, Lon: signal.Lon}) {
				signals = append(signals, signal)
			}
		}
	}

	return &Components{
		Logger:   log,
		OSM:      data,
		Graph:    graph,
		BusGraph: busGraph,
		Signals:  signals,
		Network: roadmodel.Network{
			BBox:      osmCfg.BBox,
			Nodes:     graph.Nodes(),
			Edges:     graph.Edges(),
			Source:    data.Source,
			Timestamp: data.Timestamp,
		},
	}, nil
}
