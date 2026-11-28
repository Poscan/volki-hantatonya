// Package trip — рейс автобуса: план по остановкам, GPS-наблюдения и отчёт
// о соответствии рейса маршруту.
package trip

import (
	"time"

	routemodel "surgut-transit/internal/model/route"
	"surgut-transit/pkg/geo"
)

// SampleInterval — шаг записи GPS-наблюдений рейса.
const SampleInterval = 5 * time.Second

// Sample — GPS-наблюдение автобуса.
type Sample struct {
	At       time.Time `json:"at"`
	Position geo.Point `json:"position"`
	SpeedKMH float64   `json:"speedKmh"`
	Bearing  float64   `json:"bearing"`
}

// Checkpoint — остановка с плановым временем прибытия.
type Checkpoint struct {
	Name     string    `json:"name"`
	Position geo.Point `json:"position"`
	Planned  time.Time `json:"planned"`
}

// Summary — рейс в списке рейсов симуляции.
type Summary struct {
	ID          string     `json:"id"`
	VehicleID   string     `json:"vehicleId"`
	Plate       string     `json:"plate"`
	RouteID     string     `json:"routeId"`
	RouteNumber string     `json:"routeNumber"`
	ObservedAt  time.Time  `json:"observedAt"`
	StartedAt   time.Time  `json:"startedAt"`
	FinishedAt  *time.Time `json:"finishedAt,omitempty"`
	// Partial — рейс начат не с начала кольца (автобус уже был на линии)
	Partial bool `json:"partial"`
}

// GPSOutage — интервал без GPS.
type GPSOutage struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
}

// Trip — рейс с планом и наблюдениями.
type Trip struct {
	Summary
	Route       *routemodel.Route
	Checkpoints []Checkpoint
	Samples     []Sample
	Outages     []GPSOutage
}
