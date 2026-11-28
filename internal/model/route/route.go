// Package route — автобусный маршрут: путь по улицам, остановки и светофоры.
package route

import (
	roadmodel "surgut-transit/internal/model/road"
	"surgut-transit/pkg/geo"
)

// Route — кольцевой автобусный маршрут по реальным улицам.
type Route struct {
	ID     string
	Number string
	Name   string
	// Color — цвет линии на карте, #rrggbb
	Color string
	// Line — путь по улицам; последняя точка совпадает с первой (кольцо)
	Line geo.Polyline
	// SegmentSpeedMS[i] — допустимая скорость на отрезке Line.Points[i..i+1], м/с
	SegmentSpeedMS []float64
	// SegmentStreet[i] — название улицы отрезка i (может быть пустым)
	SegmentStreet []string
	// SegmentRoads — направленные рёбра OSM, по которым идут отрезки Line
	SegmentRoads []roadmodel.RoadEdge
	// Stops — остановки по пробегу от начала кольца, по возрастанию Distance
	Stops []Stop
	// Signals — проезды через светофоры в порядке пробега по кольцу
	Signals []SignalPass
	// Vehicles — сколько автобусов выпускать на маршрут
	Vehicles int
}

// Length — длина кольца, м.
func (r *Route) Length() float64 { return r.Line.Length() }

// Stop — остановка на маршруте.
type Stop struct {
	ID       string
	Name     string
	Position geo.Point
	// Distance — пробег от начала кольца до остановки, м
	Distance float64
}

// SignalPass — положение светофора на одном проезде маршрута.
type SignalPass struct {
	Distance float64
	// Offset — смещение фазы, с
	Offset int
}
