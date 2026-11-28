package app

import (
	"context"
	"fmt"
	"io/fs"
	"strings"
	"time"

	"buf.build/go/protovalidate"
	pvinterceptor "github.com/grpc-ecosystem/go-grpc-middleware/v2/interceptors/protovalidate"
	"github.com/rs/zerolog"

	asset "surgut-transit"
	transitgrpc "surgut-transit/internal/handler/grpc"
	transithttp "surgut-transit/internal/handler/http"
	"surgut-transit/internal/model"
	"surgut-transit/internal/repository/memory"
	"surgut-transit/internal/repository/runhistory"
	"surgut-transit/internal/roadnet"
	"surgut-transit/internal/service/egts"
	"surgut-transit/internal/service/routes"
	"surgut-transit/internal/service/simulator"
	"surgut-transit/internal/service/trackmatch"
	"surgut-transit/internal/service/traffic"
	"surgut-transit/internal/service/transit"
	"surgut-transit/pkg/geo"
	"surgut-transit/pkg/grpc/gateway"
	"surgut-transit/pkg/grpc/server"
	"surgut-transit/pkg/logger"
	"surgut-transit/pkg/osm"
)

const Name = "surgut-transit"

// Run загружает дорожную сеть, строит маршруты, запускает эмуляцию и сервер
// и работает до отмены ctx.
func Run(ctx context.Context, cfg *Config) error {
	if _, err := fs.Stat(asset.Web, asset.WebDir+"/index.html"); err != nil {
		return fmt.Errorf("фронтенд не встроен: выполните make build или make run: %w", err)
	}
	log := logger.New(cfg.Logger, Name)
	runs, err := runhistory.Open(cfg.RunHistoryDir)
	if err != nil {
		return fmt.Errorf("open run history: %w", err)
	}

	gpsMatcher, err := trackmatch.New(cfg.OSRM)
	if err != nil {
		return err
	}

	// Дорожная сеть OSM: из кэша или из Overpass
	data, err := osm.Load(ctx, cfg.OSM, log)
	if err != nil {
		return err
	}
	started := time.Now()
	graph, err := roadnet.Build(data, cfg.OSM.BBox)
	if err != nil {
		return err
	}
	log.Info().
		Str("code", "roadnet_built").
		Int("nodes", graph.Nodes()).
		Int("edges", graph.Edges()).
		Int("osm_stops", len(data.Stops)).
		Dur("took", time.Since(started)).
		Msg("Дорожный граф построен")

	// In-memory хранилища; маршруты — реальные из OSM, сид — запасной вариант
	seed, err := memory.LoadSeed()
	if err != nil {
		return err
	}
	routeRepo := memory.NewRouteRepository()
	vehicleRepo := memory.NewVehicleRepository()
	built, err := buildRoutes(cfg.Routes, graph, data, seed, log)
	if err != nil {
		return err
	}

	signals := make([]osm.Node, 0, len(data.TrafficSignals))
	if data.TrafficSignalsLoaded {
		for _, signal := range data.TrafficSignals {
			if cfg.OSM.BBox.Contains(geo.Point{Lat: signal.Lat, Lon: signal.Lon}) {
				signals = append(signals, signal)
			}
		}
	}
	matcher := routes.NewSignalMatcher(graph, signals)
	for _, route := range built {
		matcher.Match(route, false)
	}
	if cfg.Routes.AdditionalGeoJSON != "" {
		additional, err := routes.LoadGeoJSON(cfg.Routes.AdditionalGeoJSON, cfg.Routes.Refs, cfg.Routes.VehiclesPerRoute)
		if err != nil {
			return fmt.Errorf("additional routes: %w", err)
		}
		known := make(map[string]bool, len(built))
		for _, route := range built {
			known[strings.ToUpper(route.Number)] = true
		}
		for _, route := range additional {
			number := strings.ToUpper(route.Number)
			if !known[number] {
				matcher.Match(route, true)
				built = append(built, route)
				known[number] = true
			}
		}
	}
	for _, route := range built {
		routeRepo.Save(route)
		log.Info().
			Str("code", "route_built").
			Str("route", route.Number).
			Str("id", route.ID).
			Str("name", route.Name).
			Float64("length_km", route.Length()/1000).
			Int("stops", len(route.Stops)).
			Int("signal_passes", len(route.Signals)).
			Int("vehicles", route.Vehicles).
			Msg("Маршрут построен по улицам")
	}

	// Custom trips use the road directions available to buses.
	busGraph, err := roadnet.BuildBus(data, cfg.OSM.BBox)
	if err != nil {
		return fmt.Errorf("build public transport road graph: %w", err)
	}
	busSignals := routes.NewSignalMatcher(busGraph, signals)
	log.Info().Int("nodes", busGraph.Nodes()).Int("edges", busGraph.Edges()).
		Bool("turn_restrictions_loaded", data.TurnRestrictionsLoaded).
		Int("bus_turn_restrictions", busGraph.TurnRestrictionCount()).Msg("Граф дорог для общественного транспорта")

	// Эмуляция движения
	simConfig := cfg.Simulation
	var catalog *traffic.Catalog
	var approved map[model.EdgeID]*traffic.Profile
	if cfg.Traffic.ProfilesPath != "" {
		catalog, approved, err = traffic.LoadFiles(cfg.Traffic, busGraph)
		if err != nil {
			return fmt.Errorf("load traffic profiles: %w", err)
		}
	}
	roadProfiles := traffic.NewRoadProfiles(cfg.Traffic, catalog, approved)
	layer := roadProfiles.GraphLayer(busGraph)
	log.Info().Int("profiles", layer.ProfileCount).Int("bound_profiles", layer.BoundProfileCount).
		Int("mapped_edges", len(layer.Edges)).Bool("enabled", layer.Enabled).Msg("Загруженность дорог")
	sim := simulator.New(simConfig, routeRepo, vehicleRepo, seed.PlateRegion, log)

	network := model.Network{
		BBox:      cfg.OSM.BBox,
		Nodes:     graph.Nodes(),
		Edges:     graph.Edges(),
		Source:    data.Source,
		Timestamp: data.Timestamp,
	}
	transitSvc := transit.NewService(network, routeRepo, sim)

	web, err := fs.Sub(asset.Web, asset.WebDir)
	if err != nil {
		return err
	}

	validator, err := protovalidate.New()
	if err != nil {
		return fmt.Errorf("failed to create protovalidate validator: %w", err)
	}

	srv := server.New(cfg.Server, log).
		AddUnaryInterceptors(
			server.RecoveryInterceptor(log),
			server.ErrorInterceptor(log),
			pvinterceptor.UnaryServerInterceptor(validator),
		).
		AddStreamInterceptors(pvinterceptor.StreamServerInterceptor(validator)).
		AddServices(
			gateway.NewPrefixGateway("/api",
				transitgrpc.NewTransitHandler(transitSvc),
				transithttp.NewDemo(routeRepo, runs, log, graph).WithSignalMatcher(matcher),
				transithttp.NewTrackMatching(gpsMatcher, runs, log),
				transithttp.NewScenarioDemo(routeRepo, graph),
				transithttp.NewSimulationAnalytics(sim),
				transithttp.NewRoutePlanner(routes.NewPlanner(busGraph, data.Stops, simConfig.MaxSpeedKMH, busSignals, roadProfiles), data.TurnRestrictionsLoaded),
				transithttp.NewRoadTraffic(layer),
				transithttp.NewTrafficSignals(data.TrafficSignalsLoaded, signals),
			).
				WithMiddlewares(gateway.DisableCORSMiddleware()),
			gateway.NewSwaggerService(cfg.Env != "prod", asset.OpenAPISpec, asset.OpenAPISpecName),
			gateway.NewStaticService("/app", web),
		)

	if cfg.EGTS.Enabled {
		sender, err := egts.NewSender(cfg.EGTS, sim.CurrentSnapshot().Vehicles, log)
		if err != nil {
			return err
		}
		egtsCtx, stop := context.WithCancel(ctx)
		snapshots, unsubscribe := sim.Subscribe()
		done := make(chan struct{})
		go func() {
			defer close(done)
			defer unsubscribe()
			sender.Run(egtsCtx, snapshots)
		}()
		defer func() {
			stop()
			<-done
		}()
	}
	go sim.Run(ctx)
	return srv.Run(ctx)
}

// buildRoutes — маршруты по источнику из конфига: реальные из OSM или
// синтетические из сида. Если в OSM для bbox маршрутов нет, берётся сид.
func buildRoutes(cfg RoutesConfig, graph *roadnet.Graph, data *osm.Data, seed *memory.Seed, log *zerolog.Logger) ([]*model.Route, error) {
	opts := routes.DefaultOptions()
	if cfg.Source != RoutesSeed {
		built := routes.BuildFromOSM(graph, data.Routes, data.Stops,
			routes.OSMOptions{Refs: cfg.Refs, VehiclesPerRoute: cfg.VehiclesPerRoute}, opts, log)
		if len(built) > 0 {
			log.Info().Str("code", "routes_from_osm").Int("osm_relations", len(data.Routes)).Int("routes", len(built)).
				Msg("Маршруты взяты из OSM")

			return built, nil
		}
		log.Warn().Str("code", "routes_osm_empty").Int("osm_relations", len(data.Routes)).
			Msg("В OSM нет автобусных маршрутов для этой области, беру маршруты из сида")
	}

	built := make([]*model.Route, 0, len(seed.Routes))
	for _, rs := range seed.Routes {
		route, err := routes.Build(graph, rs, data.Stops, opts, log)
		if err != nil {
			return nil, err
		}
		built = append(built, route)
	}

	return built, nil
}
