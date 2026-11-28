// Package vehicle — автобус на линии.
package vehicle

import (
	"time"

	"surgut-transit/pkg/geo"
)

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
	// NextStop — индекс следующей (или текущей, если стоит) остановки маршрута
	NextStop int
	// Laps — сколько кругов пройдено
	Laps      int
	UpdatedAt time.Time

	// GPSUnavailable — координаты и состояние относятся к последнему приёму GPS
	GPSUnavailable bool
}

// Snapshot — положения всех автобусов на момент At (реальное время) и
// SimulationAt (время эмуляции).
type Snapshot struct {
	At           time.Time
	SimulationAt time.Time
	Vehicles     []Vehicle
}
