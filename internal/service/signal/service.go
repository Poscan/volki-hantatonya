// Package signal — светофоры OSM для карты: где стоят и как переключаются.
package signal

import (
	"surgut-transit/internal/algo/trafficsignal"
	"surgut-transit/internal/client/osm"
	signalmodel "surgut-transit/internal/model/signal"
)

type Service struct {
	signals signalmodel.Signals
}

// NewService — светофоры nodes; available — светофоры выгружались из OSM.
func NewService(available bool, nodes []osm.Node) *Service {
	signals := signalmodel.Signals{
		Available: available,
		Signals:   make([]signalmodel.Signal, 0, len(nodes)),
	}
	for _, phase := range trafficsignal.Phases() {
		signals.Phases = append(signals.Phases, signalmodel.Phase{Color: phase.Color, Seconds: phase.Seconds})
	}
	for _, node := range nodes {
		signals.Signals = append(signals.Signals, signalmodel.Signal{
			ID: node.ID, Lat: node.Lat, Lon: node.Lon, Offset: trafficsignal.Offset(node.ID),
		})
	}

	return &Service{signals: signals}
}

// Signals — светофоры и цикл фаз.
func (s *Service) Signals() signalmodel.Signals { return s.signals }
