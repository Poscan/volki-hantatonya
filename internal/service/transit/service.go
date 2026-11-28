// Package transit — чтение маршрутов, сети и положений автобусов.
package transit

import (
	"cmp"
	"context"
	"slices"

	"surgut-transit/internal/error/route/domain"
	roadmodel "surgut-transit/internal/model/road"
	routemodel "surgut-transit/internal/model/route"
	vehiclemodel "surgut-transit/internal/model/vehicle"
	"surgut-transit/internal/service"
)

type Service struct {
	network roadmodel.Network
	routes  service.RouteRepository
	sim     service.Simulator
}

func NewService(network roadmodel.Network, routes service.RouteRepository, sim service.Simulator) *Service {
	return &Service{network: network, routes: routes, sim: sim}
}

func (s *Service) Network() roadmodel.Network { return s.network }

func (s *Service) Routes() []*routemodel.Route { return s.routes.FindAll() }

func (s *Service) Route(id string) (*routemodel.Route, error) {
	r := s.routes.FindByID(id)
	if r == nil {
		return nil, domain.NewRouteNotFoundError(id)
	}

	return r, nil
}

// Vehicles — последний снимок; routeID != "" — только для этого маршрута.
func (s *Service) Vehicles(routeID string) (vehiclemodel.Snapshot, error) {
	if routeID != "" {
		if _, err := s.Route(routeID); err != nil {
			return vehiclemodel.Snapshot{}, err
		}
	}

	snap := filterSnapshot(s.sim.CurrentSnapshot(), routeID)
	snap.Vehicles = slices.Clone(snap.Vehicles)
	slices.SortFunc(snap.Vehicles, func(a, b vehiclemodel.Vehicle) int { return cmp.Compare(a.ID, b.ID) })

	return snap, nil
}

func filterSnapshot(snap vehiclemodel.Snapshot, routeID string) vehiclemodel.Snapshot {
	if routeID == "" {
		return snap
	}
	vehicles := make([]vehiclemodel.Vehicle, 0)
	for _, vehicle := range snap.Vehicles {
		if vehicle.RouteID == routeID {
			vehicles = append(vehicles, vehicle)
		}
	}
	snap.Vehicles = vehicles
	return snap
}

// Watch вызывает fn на каждый снимок положений до отмены ctx или ошибки fn.
func (s *Service) Watch(ctx context.Context, routeID string, fn func(vehiclemodel.Snapshot) error) error {
	if routeID != "" {
		if _, err := s.Route(routeID); err != nil {
			return err
		}
	}

	ch, cancel := s.sim.Subscribe()
	defer cancel()

	for {
		select {
		case <-ctx.Done():
			return nil
		case snap, ok := <-ch:
			if !ok {
				return nil
			}
			if err := fn(filterSnapshot(snap, routeID)); err != nil {
				return err
			}
		}
	}
}

// TickMS — шаг рассылки положений, мс.
func (s *Service) TickMS() int32 { return int32(s.sim.Tick().Milliseconds()) }
