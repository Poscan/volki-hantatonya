// Package model — маршруты, остановки и автобусы.
package model

import (
	"time"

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
	// SegmentRoads identifies the directed OSM edges aligned with Line.
	SegmentRoads []RoadEdge
	// Stops — остановки по пробегу от начала кольца, по возрастанию Distance
	Stops []Stop
	// Signals — проезды через светофоры в порядке пробега по кольцу.
	Signals []SignalPass
	// Vehicles — сколько автобусов выпускать на маршрут
	Vehicles int
}

// EdgeID identifies a directed, adjacent pair of nodes within an OSM way.
type EdgeID struct {
	Way  int64 `json:"way"`
	From int64 `json:"from"`
	To   int64 `json:"to"`
}

type RoadEdge struct {
	ID      EdgeID
	Highway string
	Name    string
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
	Offset   int // смещение фазы в секундах
}

// VehicleStatus — что делает автобус.
type VehicleStatus string

const (
	VehicleMoving   VehicleStatus = "moving"
	VehicleAtStop   VehicleStatus = "at_stop"
	VehicleAtSignal VehicleStatus = "at_signal"
)

// Vehicle — автобус на линии: состояние на момент UpdatedAt.
type Vehicle struct {
	ID      string
	RouteID string
	Plate   string

	Position geo.Point
	// Bearing — азимут движения, градусы от севера
	Bearing float64
	SpeedMS float64
	// Distance — пробег от начала кольца, м
	Distance float64
	Status   VehicleStatus
	// NextStop — индекс следующей (или текущей, если стоит) остановки в Route.Stops
	NextStop int
	// Laps — сколько кругов пройдено
	Laps      int
	UpdatedAt time.Time

	// GPSUnavailable — координаты и состояние относятся к последнему приёму GPS.
	GPSUnavailable bool
}

// Network — сведения о загруженной дорожной сети.
type Network struct {
	BBox      geo.BBox
	Nodes     int
	Edges     int
	Source    string
	Timestamp string
}
