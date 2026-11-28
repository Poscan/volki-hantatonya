// Package road — дорожная сеть OSM: рёбра и сведения о загруженной сети.
package road

import "surgut-transit/pkg/geo"

// EdgeID — направленная пара соседних узлов одной линии OSM.
type EdgeID struct {
	Way  int64 `json:"way"`
	From int64 `json:"from"`
	To   int64 `json:"to"`
}

// RoadEdge — ребро дороги с классом и названием улицы.
type RoadEdge struct {
	ID      EdgeID
	Highway string
	Name    string
}

// Network — сведения о загруженной дорожной сети.
type Network struct {
	BBox      geo.BBox
	Nodes     int
	Edges     int
	Source    string
	Timestamp string
}
