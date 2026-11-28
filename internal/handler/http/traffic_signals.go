package http

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"google.golang.org/grpc"

	"surgut-transit/pkg/geo"
	"surgut-transit/pkg/osm"
)

type trafficSignalsResponse struct {
	Available bool       `json:"available"`
	Signals   []osm.Node `json:"signals"`
}

type TrafficSignals struct {
	response trafficSignalsResponse
}

func NewTrafficSignals(data *osm.Data, bounds geo.BBox) *TrafficSignals {
	response := trafficSignalsResponse{Available: data.TrafficSignalsLoaded, Signals: []osm.Node{}}
	for _, node := range data.TrafficSignals {
		if bounds.Contains(geo.Point{Lat: node.Lat, Lon: node.Lon}) {
			response.Signals = append(response.Signals, node)
		}
	}
	return &TrafficSignals{response: response}
}

func (s *TrafficSignals) Register(*grpc.Server) {}

func (s *TrafficSignals) RegisterGateway(_ context.Context, mux *runtime.ServeMux, _ string, _ []grpc.DialOption) error {
	return mux.HandlePath(http.MethodGet, "/api/v1/traffic-signals", s.serve)
}

func (s *TrafficSignals) serve(w http.ResponseWriter, _ *http.Request, _ map[string]string) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(s.response)
}
