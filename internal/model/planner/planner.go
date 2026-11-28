// Package planner — рейс, спланированный по выбранным остановкам: путь по улицам
// с временем, ожидания на светофорах и разворот на конечной.
package planner

import (
	"time"

	"surgut-transit/pkg/geo"
)

// Stop — остановка, доступная для планирования.
type Stop struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Position geo.Point `json:"position"`
}

type Visit struct {
	Stop
	RoadPosition geo.Point `json:"roadPosition"`
	Seconds      float64   `json:"seconds"`
}

type RoutePoint struct {
	geo.Point
	Seconds             float64 `json:"seconds"`
	DistanceM           float64 `json:"distanceM"`
	TrafficDelaySeconds float64 `json:"trafficDelaySeconds"`
}

type SignalWait struct {
	Position    geo.Point `json:"position"`
	FromSeconds float64   `json:"fromSeconds"`
	ToSeconds   float64   `json:"toSeconds"`
}

type Turnaround struct {
	StopIndex        int     `json:"stopIndex"`
	PathIndex        int     `json:"pathIndex"`
	DistanceM        float64 `json:"distanceM"`
	ArrivalSeconds   float64 `json:"arrivalSeconds"`
	DepartureSeconds float64 `json:"departureSeconds"`
}

type Closure struct {
	Position    geo.Point `json:"position"`
	FromSeconds float64   `json:"fromSeconds"`
	ToSeconds   *float64  `json:"toSeconds,omitempty"`
}

type RoadClosure struct {
	Closure
	RoadPosition geo.Point `json:"roadPosition"`
	RoadName     string    `json:"roadName"`
}

type SkippedStop struct {
	Stop
	Seconds float64 `json:"seconds"`
}

type Detour struct {
	FromSeconds    float64 `json:"fromSeconds"`
	ToSeconds      float64 `json:"toSeconds"`
	ExtraDistanceM float64 `json:"extraDistanceM"`
	ExtraSeconds   float64 `json:"extraSeconds"`
}

type PlannedRoute struct {
	Turnaround          *Turnaround   `json:"turnaround,omitempty"`
	TrafficEnabled      bool          `json:"trafficEnabled"`
	TrafficDelaySeconds float64       `json:"trafficDelaySeconds"`
	DepartureAt         time.Time     `json:"departureAt"`
	SignalWaits         []SignalWait  `json:"signalWaits"`
	Number              string        `json:"number"`
	Stops               []Visit       `json:"stops"`
	Path                []RoutePoint  `json:"path"`
	DistanceM           float64       `json:"distanceM"`
	DurationSeconds     float64       `json:"durationSeconds"`
	Closures            []RoadClosure `json:"closures"`
	SkippedStops        []SkippedStop `json:"skippedStops"`
	Detours             []Detour      `json:"detours"`
}

type Convoy struct {
	PlannedRoute
	Followers       []PlannedRoute `json:"followers"`
	IntervalSeconds float64        `json:"intervalSeconds"`
}
