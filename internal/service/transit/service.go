// Package transit — чтение маршрутов, сети и положений автобусов.
package transit

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	"surgut-transit/internal/model"
	"surgut-transit/internal/service/simulator"
	"surgut-transit/pkg/apierror"
	"surgut-transit/pkg/errs"
)

// RouteNotFoundError — маршрута нет.
type RouteNotFoundError struct {
	*errs.DomainError
}

func NewRouteNotFoundError(id string) *RouteNotFoundError {
	return &RouteNotFoundError{&errs.DomainError{
		Code:    "route_not_found",
		Message: fmt.Sprintf("маршрут %s не найден", id),
	}}
}

func (e *RouteNotFoundError) GetAPIError() *apierror.Error {
	return apierror.NotFound(e.Code).WithDetails(errs.ComputeErrorDetails(e)).WithCause(e)
}

type Routes interface {
	FindAll() []*model.Route
	FindByID(id string) *model.Route
}

type Service struct {
	network model.Network
	routes  Routes
	sim     *simulator.Simulator
}

func NewService(network model.Network, routes Routes, sim *simulator.Simulator) *Service {
	return &Service{network: network, routes: routes, sim: sim}
}

func (s *Service) Network() model.Network { return s.network }

func (s *Service) Routes() []*model.Route { return s.routes.FindAll() }

func (s *Service) Route(id string) (*model.Route, error) {
	r := s.routes.FindByID(id)
	if r == nil {
		return nil, NewRouteNotFoundError(id)
	}

	return r, nil
}

// Vehicles — последний снимок; routeID != "" — только для этого маршрута.
func (s *Service) Vehicles(routeID string) (simulator.Snapshot, error) {
	if routeID != "" {
		if _, err := s.Route(routeID); err != nil {
			return simulator.Snapshot{}, err
		}
	}

	snap := filterSnapshot(s.sim.CurrentSnapshot(), routeID)
	snap.Vehicles = slices.Clone(snap.Vehicles)
	slices.SortFunc(snap.Vehicles, func(a, b model.Vehicle) int { return cmp.Compare(a.ID, b.ID) })

	return snap, nil
}

func filterSnapshot(snap simulator.Snapshot, routeID string) simulator.Snapshot {
	if routeID == "" {
		return snap
	}
	vehicles := make([]model.Vehicle, 0)
	for _, vehicle := range snap.Vehicles {
		if vehicle.RouteID == routeID {
			vehicles = append(vehicles, vehicle)
		}
	}
	snap.Vehicles = vehicles
	return snap
}

// Watch вызывает fn на каждый снимок положений до отмены ctx или ошибки fn.
func (s *Service) Watch(ctx context.Context, routeID string, fn func(simulator.Snapshot) error) error {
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
