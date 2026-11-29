package app

import (
	"context"
	"fmt"
	"io/fs"
	"path/filepath"

	"buf.build/go/protovalidate"
	pvinterceptor "github.com/grpc-ecosystem/go-grpc-middleware/v2/interceptors/protovalidate"

	asset "surgut-transit"
	"surgut-transit/internal/app/boot"
	"surgut-transit/internal/client/egts"
	"surgut-transit/internal/client/osm"
	tileclient "surgut-transit/internal/client/tile"
	buildinghttp "surgut-transit/internal/handler/building/http"
	plannerhttp "surgut-transit/internal/handler/planner/http"
	signalhttp "surgut-transit/internal/handler/signal/http"
	tilehttp "surgut-transit/internal/handler/tile/http"
	traffichttp "surgut-transit/internal/handler/traffic/http"
	transitgrpc "surgut-transit/internal/handler/transit/grpc"
	triphttp "surgut-transit/internal/handler/trip/http"
	buildingrepo "surgut-transit/internal/repository/building"
	routerepo "surgut-transit/internal/repository/route"
	tilerepo "surgut-transit/internal/repository/tile"
	buildingsvc "surgut-transit/internal/service/building"
	plannersvc "surgut-transit/internal/service/planner"
	routesvc "surgut-transit/internal/service/route"
	signalsvc "surgut-transit/internal/service/signal"
	"surgut-transit/internal/service/simulator"
	tilesvc "surgut-transit/internal/service/tile"
	"surgut-transit/internal/service/traffic"
	"surgut-transit/internal/service/transit"
	tripsvc "surgut-transit/internal/service/trip"
	"surgut-transit/pkg/grpc/gateway"
	"surgut-transit/pkg/grpc/server"
)

const Name = "surgut-transit"

// StartApplication собирает сервис: дорожная сеть OSM, маршруты, эмуляция
// движения, API и фронт; работает до отмены ctx.
func StartApplication(ctx context.Context, cfg *Config) error {
	web, err := fs.Sub(asset.Web, asset.WebDir)
	if err != nil {
		return err
	}
	if _, err := fs.Stat(web, "index.html"); err != nil {
		return fmt.Errorf("фронтенд не встроен: выполните make build или make run: %w", err)
	}

	portalStops, err := routesvc.PortalStops(cfg.Routes.AdditionalGeoJSON)
	if err != nil {
		return fmt.Errorf("additional routes: %w", err)
	}
	components, err := boot.Configure(ctx, cfg.Logger, cfg.OSM, cfg.Routes.AllowedHighways, portalStops, Name)
	if err != nil {
		return err
	}
	logger := components.Logger
	data := components.OSM

	// Маршруты: из OSM или сида, плюс GeoJSON; светофоры на пути
	seed, err := routerepo.LoadSeed()
	if err != nil {
		return err
	}
	routes, err := routesvc.BuildCatalog(cfg.Routes, components.Graph, data, seed.Routes,
		routesvc.NewSignalMatcher(components.Graph, components.Signals), logger)
	if err != nil {
		return err
	}
	routeRepo := routerepo.NewMemoryRepository()
	for _, route := range routes {
		routeRepo.Save(route)
		logger.Info().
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

	// Загруженность дорог
	roadProfiles, err := traffic.NewRoadProfilesFromConfig(cfg.Traffic, components.BusGraph)
	if err != nil {
		return err
	}
	trafficLayer := roadProfiles.GraphLayer(components.BusGraph)
	logger.Info().
		Int("profiles", trafficLayer.ProfileCount).
		Int("bound_profiles", trafficLayer.BoundProfileCount).
		Int("mapped_edges", len(trafficLayer.Edges)).
		Bool("enabled", trafficLayer.Enabled).
		Msg("Загруженность дорог")

	// Эмуляция движения и чтение положений
	sim := simulator.New(cfg.Simulation, routeRepo, seed.PlateRegion, logger)
	sim.RecordHistory(components.BusGraph)
	transitSvc := transit.NewService(components.Network, routeRepo, sim)
	tripSvc := tripsvc.NewService(sim, cfg.Analytics)

	// Планирование рейса по выбранным остановкам
	plannerSvc := plannersvc.NewService(
		components.BusGraph,
		data.Stops,
		cfg.Simulation.MaxSpeedKMH,
		routesvc.NewSignalMatcher(components.BusGraph, components.Signals),
		roadProfiles,
		data.TurnRestrictionsLoaded,
	)

	// Светофоры для карт
	signalSvc := signalsvc.NewService(data.TrafficSignalsLoaded, components.Signals)

	// Тайлы карты: кэш на диске с подкачкой из OpenStreetMap
	tileConfig, clamped := cfg.Tiles.Effective()
	if len(clamped) > 0 {
		logger.Warn().Str("code", "tiles_osmf_limits").Strs("clamped", clamped).
			Msg("Тайлы: для tile.openstreetmap.org действуют ограничения OSMF, настройки урезаны")
	}
	tileRepo, err := tilerepo.NewDiskRepository(tileConfig.CacheDir)
	if err != nil {
		return err
	}
	tileSvc := tilesvc.NewService(
		tileConfig,
		tileclient.NewClient(tileConfig.Upstream, tileConfig.UserAgent, tileConfig.Timeout),
		tileRepo,
		logger,
	)

	// Здания для 3D-карты: выгружаются из OSM при первом обращении
	buildingSvc := buildingsvc.NewService(
		osm.NewClient(cfg.OSM, logger),
		buildingrepo.NewDiskRepository(filepath.Join(filepath.Dir(cfg.OSM.CachePath), "surgut-buildings.geojson.gz")),
		logger,
	)

	// gRPC и REST
	validator, err := protovalidate.New()
	if err != nil {
		return fmt.Errorf("failed to create protovalidate validator: %w", err)
	}
	srv := server.New(cfg.Server, logger).
		AddUnaryInterceptors(
			server.RecoveryInterceptor(logger),
			server.ErrorInterceptor(logger),
			pvinterceptor.UnaryServerInterceptor(validator),
		).
		AddStreamInterceptors(pvinterceptor.StreamServerInterceptor(validator)).
		AddServices(
			gateway.
				NewPrefixGateway("/api",
					transitgrpc.NewTransitAPIHandler(logger, transitSvc),
					plannerhttp.NewPlannerAPIHandler(logger, plannerSvc),
					traffichttp.NewTrafficAPIHandler(trafficLayer),
					triphttp.NewTripsAPIHandler(tripSvc),
					signalhttp.NewSignalsAPIHandler(signalSvc),
					buildinghttp.NewBuildingsAPIHandler(logger, buildingSvc),
				).
				WithMiddlewares(gateway.DisableCORSMiddleware()),
			gateway.NewSwaggerService(cfg.Env != "prod", asset.OpenAPISpec, asset.OpenAPISpecName),
			gateway.NewStaticService("/app", web),
			tilehttp.NewTileAPIHandler(logger, tileSvc),
		)

	// Телеметрия во внешнюю систему по ЕГТС
	if cfg.EGTS.Enabled {
		sender, err := egts.NewSender(cfg.EGTS, sim.CurrentSnapshot().Vehicles, logger)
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
	// прогрев обзорных масштабов тайлов в фоне: сервер стартует сразу
	go tileSvc.Prefetch(ctx)
	go buildingSvc.Warm(ctx)

	return srv.Run(ctx)
}
