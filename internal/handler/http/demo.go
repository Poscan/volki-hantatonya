package http

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"github.com/rs/zerolog"
	"google.golang.org/grpc"

	"surgut-transit/internal/model"
	"surgut-transit/internal/repository/runhistory"
	"surgut-transit/internal/roadnet"
	"surgut-transit/internal/service/assessment"
	routesvc "surgut-transit/internal/service/routes"
)

type routes interface {
	FindByID(string) *model.Route
	FindAll() []*model.Route
}

type Demo struct {
	routes        routes
	signalMatcher *routesvc.SignalMatcher
	graph         *roadnet.Graph
	runs          *runhistory.Store
	log           *zerolog.Logger
	start         time.Time
}

func NewDemo(routes routes, runs *runhistory.Store, log *zerolog.Logger, graph *roadnet.Graph) *Demo {
	now := time.Now().In(surgut)
	return &Demo{
		routes: routes, graph: graph, runs: runs, log: log,
		start: time.Date(now.Year(), now.Month(), now.Day(), 8, 0, 0, 0, now.Location()),
	}
}

func (d *Demo) WithSignalMatcher(matcher *routesvc.SignalMatcher) *Demo {
	d.signalMatcher = matcher
	return d
}

var surgut = time.FixedZone("Сургут", 5*60*60)

var liveStart = time.Date(2026, 1, 1, 8, 0, 0, 0, surgut)

func (d *Demo) Register(*grpc.Server) {}

func (d *Demo) RegisterGateway(_ context.Context, mux *runtime.ServeMux, _ string, _ []grpc.DialOption) error {
	if err := mux.HandlePath(http.MethodGet, "/api/v1/demo/trip", d.serve); err != nil {
		return err
	}
	if err := mux.HandlePath(http.MethodGet, "/api/v1/demo/trips/stream", d.stream); err != nil {
		return err
	}
	if err := mux.HandlePath(http.MethodPost, "/api/v1/demo/trips/stream", d.streamScenario); err != nil {
		return err
	}
	return d.registerRunExports(mux)
}

func (d *Demo) serve(w http.ResponseWriter, r *http.Request, _ map[string]string) {
	query := r.URL.Query()
	route := d.routes.FindByID(query.Get("route_id"))
	if route == nil {
		http.Error(w, "Маршрут не найден", http.StatusNotFound)
		return
	}
	scenario := query.Get("scenario")
	if scenario == "" {
		scenario = assessment.Normal
	}
	if scenario != assessment.Normal && scenario != assessment.Incidents {
		http.Error(w, "Неизвестный сценарий", http.StatusBadRequest)
		return
	}
	threshold := float64(assessment.DemoThresholdM)
	if value := query.Get("threshold_m"); value != "" {
		parsed, err := strconv.ParseFloat(value, 64)
		if err != nil || math.IsNaN(parsed) || parsed < 25 || parsed > 250 {
			http.Error(w, "Порог должен быть от 25 до 250 м", http.StatusBadRequest)
			return
		}
		threshold = parsed
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(assessment.Demo(route, scenario, d.start, threshold, d.graph))
}

func (d *Demo) stream(w http.ResponseWriter, r *http.Request, _ map[string]string) {
	config, err := d.fleetConfig(r.URL.RawQuery)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if len(config.routes) == 0 {
		http.Error(w, "Нет маршрутов для симуляции", http.StatusNotFound)
		return
	}
	d.serveFleet(w, r, config, assessment.NewFleetRun(config.routes, config.departures, d.graph))
}

func (d *Demo) serveFleet(w http.ResponseWriter, r *http.Request, config fleetConfig, demo *assessment.LiveDemo) {
	if config.gpsGapSeed != nil {
		demo.AddRandomGPSGaps(*config.gpsGapSeed)
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	controller := http.NewResponseController(w)
	const interval = 200 * time.Millisecond
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	step := interval * time.Duration(config.speed)
	for at := config.startAt; ; at = demo.NextFrameAt(at, step) {
		if r.Context().Err() != nil {
			return
		}
		frame := demo.Advance(at)
		data, err := json.Marshal(frame)
		if err != nil {
			return
		}
		if frame.Done {
			if r.Context().Err() != nil {
				return
			}
			result, ok := demo.Result()
			if !ok {
				d.log.Error().Str("run_id", frame.RunID).Msg("Не удалось собрать результат прогона")
				return
			}
			if err := d.runs.Save(result.Archive(config.startAt, frame.At, time.Now())); err != nil {
				d.log.Error().Err(err).Str("run_id", frame.RunID).Msg("Не удалось сохранить прогон")
				return
			}
		}
		if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
			return
		}
		if err := controller.Flush(); err != nil || frame.Done {
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
		}
	}
}
