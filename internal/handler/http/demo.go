package http

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"google.golang.org/grpc"

	"surgut-transit/internal/model"
	"surgut-transit/internal/service/assessment"
)

type routes interface {
	FindByID(string) *model.Route
}

type Demo struct {
	routes routes
	start  time.Time
}

func NewDemo(routes routes) *Demo {
	now := time.Now().In(time.FixedZone("Сургут", 5*60*60))
	return &Demo{routes: routes, start: time.Date(now.Year(), now.Month(), now.Day(), 8, 0, 0, 0, now.Location())}
}

func (d *Demo) Register(*grpc.Server) {}

func (d *Demo) RegisterGateway(_ context.Context, mux *runtime.ServeMux, _ string, _ []grpc.DialOption) error {
	return mux.HandlePath(http.MethodGet, "/api/v1/demo/trip", d.serve)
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
	threshold := 65.0
	if value := query.Get("threshold_m"); value != "" {
		parsed, err := strconv.ParseFloat(value, 64)
		if err != nil || math.IsNaN(parsed) || parsed < 25 || parsed > 250 {
			http.Error(w, "Порог должен быть от 25 до 250 м", http.StatusBadRequest)
			return
		}
		threshold = parsed
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(assessment.Demo(route, scenario, d.start, threshold))
}
