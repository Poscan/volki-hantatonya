// Package transit — чтение маршрутов, сети и положений автобусов.
package transit

import (
	"context"
	"fmt"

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

type Vehicles interface {
	FindAll(routeID string) []model.Vehicle
}

type Service struct {
	network  model.Network
	routes   Routes
	vehicles Vehicles
	sim      *simulator.Simulator
}

func NewService(network model.Network, routes Routes, vehicles Vehicles, sim *simulator.Simulator) *Service {
	return &Service{network: network, routes: routes, vehicles: vehicles, sim: sim}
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

// Vehicles — текущие положения; routeID != "" — только этого маршрута.
func (s *Service) Vehicles(routeID string) ([]model.Vehicle, error) {
	if routeID != "" {
		if _, err := s.Route(routeID); err != nil {
			return nil, err
		}
	}

	return s.vehicles.FindAll(routeID), nil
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
			if routeID != "" {
				filtered := make([]model.Vehicle, 0, len(snap.Vehicles))
				for _, v := range snap.Vehicles {
					if v.RouteID == routeID {
						filtered = append(filtered, v)
					}
				}
				snap.Vehicles = filtered
			}
			if err := fn(snap); err != nil {
				return err
			}
		}
	}
}

// TickMS — шаг рассылки положений, мс.
func (s *Service) TickMS() int32 { return int32(s.sim.Tick().Milliseconds()) }
