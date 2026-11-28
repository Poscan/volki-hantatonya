package http

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"google.golang.org/grpc"

	"surgut-transit/internal/trafficsignal"
	"surgut-transit/pkg/osm"
)

type trafficSignal struct {
	osm.Node
	Offset int `json:"offset"`
}

type trafficSignalsResponse struct {
	Available bool                  `json:"available"`
	Signals   []trafficSignal       `json:"signals"`
	Phases    []trafficsignal.Phase `json:"phases"`
}

type TrafficSignals struct {
	response trafficSignalsResponse
}

func NewTrafficSignals(available bool, signals []osm.Node) *TrafficSignals {
	phases := trafficsignal.Phases()
	response := trafficSignalsResponse{
		Available: available,
		Signals:   make([]trafficSignal, 0, len(signals)),
		Phases:    phases[:],
	}
	for _, node := range signals {
		response.Signals = append(response.Signals, trafficSignal{Node: node, Offset: trafficsignal.Offset(node.ID)})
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
