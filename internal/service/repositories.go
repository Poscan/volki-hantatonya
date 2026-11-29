// Package service — интерфейсы зависимостей сервисов.
package service

import (
	routemodel "surgut-transit/internal/model/route"
	tilemodel "surgut-transit/internal/model/tile"
)

// RouteRepository — маршруты, построенные при старте.
type RouteRepository interface {
	FindAll() []*routemodel.Route
	// FindByID — маршрут; nil, если его нет
	FindByID(id string) *routemodel.Route
}

// TileRepository — тайлы карты на диске.
type TileRepository interface {
	Has(t tilemodel.Coord) bool
	// Find — тайл и метаданные; ошибка с os.ErrNotExist — тайла нет
	Find(t tilemodel.Coord) ([]byte, tilemodel.Meta, error)
	Save(t tilemodel.Coord, data []byte, m tilemodel.Meta) error
	SaveMeta(t tilemodel.Coord, m tilemodel.Meta) error
}

// BuildingRepository — кэш зданий (сжатый GeoJSON).
type BuildingRepository interface {
	// Find — ошибка с os.ErrNotExist — кэша нет
	Find() ([]byte, error)
	Save(data []byte) error
}
