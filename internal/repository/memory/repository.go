// Package memory — in-memory хранилища маршрутов и автобусов.
package memory

import (
	"slices"
	"sync"

	"surgut-transit/internal/model"
)

// RouteRepository — маршруты; заполняется при старте и дальше только читается.
type RouteRepository struct {
	mu     sync.RWMutex
	order  []string
	routes map[string]*model.Route
}

func NewRouteRepository() *RouteRepository {
	return &RouteRepository{routes: map[string]*model.Route{}}
}

// Save добавляет маршрут или заменяет маршрут с тем же ID.
func (r *RouteRepository) Save(route *model.Route) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, ok := r.routes[route.ID]; !ok {
		r.order = append(r.order, route.ID)
	}
	r.routes[route.ID] = route
}

// FindAll — маршруты в порядке добавления.
func (r *RouteRepository) FindAll() []*model.Route {
	r.mu.RLock()
	defer r.mu.RUnlock()

	routes := make([]*model.Route, 0, len(r.order))
	for _, id := range r.order {
		routes = append(routes, r.routes[id])
	}

	return routes
}

// FindByID — маршрут; nil, если его нет.
func (r *RouteRepository) FindByID(id string) *model.Route {
	r.mu.RLock()
	defer r.mu.RUnlock()

	return r.routes[id]
}

// VehicleRepository — текущее состояние автобусов.
type VehicleRepository struct {
	mu       sync.RWMutex
	vehicles map[string]model.Vehicle
}

func NewVehicleRepository() *VehicleRepository {
	return &VehicleRepository{vehicles: map[string]model.Vehicle{}}
}

// SaveAll сохраняет состояние автобусов разом.
func (r *VehicleRepository) SaveAll(vehicles []model.Vehicle) {
	r.mu.Lock()
	defer r.mu.Unlock()

	for _, v := range vehicles {
		r.vehicles[v.ID] = v
	}
}

// FindAll — автобусы по ID; routeID != "" — только этого маршрута.
func (r *VehicleRepository) FindAll(routeID string) []model.Vehicle {
	r.mu.RLock()
	defer r.mu.RUnlock()

	vehicles := make([]model.Vehicle, 0, len(r.vehicles))
	for _, v := range r.vehicles {
		if routeID == "" || v.RouteID == routeID {
			vehicles = append(vehicles, v)
		}
	}
	slices.SortFunc(vehicles, func(a, b model.Vehicle) int {
		switch {
		case a.ID < b.ID:
			return -1
		case a.ID > b.ID:
			return 1
		default:
			return 0
		}
	})

	return vehicles
}
