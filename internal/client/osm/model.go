package osm

import "surgut-transit/pkg/geo"

// Node — узел OSM.
type Node struct {
	ID              int64   `json:"id"`
	Lat             float64 `json:"lat"`
	Lon             float64 `json:"lon"`
	SignalDirection string  `json:"-"`
}

// Way — линия OSM: последовательность узлов и теги.
type Way struct {
	ID    int64             `json:"id"`
	Nodes []int64           `json:"nodes"`
	Tags  map[string]string `json:"tags"`
}

// StopKind — как остановка размечена в OSM.
type StopKind uint8

const (
	// StopPlatform — место ожидания у дороги: highway=bus_stop или public_transport=platform
	StopPlatform StopKind = iota + 1
	// StopPosition — точка остановки автобуса на самой дороге: public_transport=stop_position
	StopPosition
)

// Stop — реальная автобусная остановка OSM.
type Stop struct {
	ID   int64
	Lat  float64
	Lon  float64
	Name string
	Kind StopKind
}

// Route — автобусный маршрут OSM (relation route=bus): одно направление
// или кольцо.
type Route struct {
	ID     int64
	Ref    string
	Name   string
	From   string
	To     string
	Colour string
	// Ways — геометрия линий маршрута в порядке следования участников relation
	// (каждая линия может быть записана в любую сторону; обрезано по bbox)
	Ways [][]geo.Point
}

// Data — выгрузка дорожной сети.
type Data struct {
	Nodes map[int64]Node
	Ways  []Way
	// Stops — автобусные остановки в bbox
	Stops []Stop
	// Routes — автобусные маршруты OSM, проходящие через bbox
	Routes                 []Route
	TrafficSignals         []Node
	TrafficSignalsLoaded   bool
	TurnRestrictions       []TurnRestriction
	TurnRestrictionsLoaded bool
	// Timestamp — актуальность данных OSM по версии Overpass
	Timestamp string
	// Source — откуда загружено: кэш или адрес Overpass
	Source string
}
