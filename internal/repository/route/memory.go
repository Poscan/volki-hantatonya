// Package route — маршруты в памяти: заполняются при старте и дальше только читаются.
package route

import (
	"sync"

	routemodel "surgut-transit/internal/model/route"
)

// RouteRepository — маршруты; заполняется при старте и дальше только читается.
type RouteRepository struct {
	mu     sync.RWMutex
	order  []string
	routes map[string]*routemodel.Route
}

func NewMemoryRepository() *RouteRepository {
	return &RouteRepository{routes: map[string]*routemodel.Route{}}
}

// Save добавляет маршрут или заменяет маршрут с тем же ID.
func (r *RouteRepository) Save(route *routemodel.Route) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, ok := r.routes[route.ID]; !ok {
		r.order = append(r.order, route.ID)
	}
	r.routes[route.ID] = route
}

// FindAll — маршруты в порядке добавления.
func (r *RouteRepository) FindAll() []*routemodel.Route {
	r.mu.RLock()
	defer r.mu.RUnlock()

	routes := make([]*routemodel.Route, 0, len(r.order))
	for _, id := range r.order {
		routes = append(routes, r.routes[id])
	}

	return routes
}

// FindByID — маршрут; nil, если его нет.
func (r *RouteRepository) FindByID(id string) *routemodel.Route {
	r.mu.RLock()
	defer r.mu.RUnlock()

	return r.routes[id]
}
