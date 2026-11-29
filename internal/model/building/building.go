// Package building — здания OSM для 3D-карты в формате GeoJSON.
package building

// Collection — GeoJSON FeatureCollection зданий.
type Collection struct {
	Type     string    `json:"type"`
	Features []Feature `json:"features"`
}

type Feature struct {
	Type       string     `json:"type"`
	Properties Properties `json:"properties"`
	Geometry   Geometry   `json:"geometry"`
}

type Properties struct {
	// Height — высота здания, м
	Height float64 `json:"height"`
}

// Geometry — Polygon: кольца из точек [долгота, широта].
type Geometry struct {
	Type        string         `json:"type"`
	Coordinates [][][2]float64 `json:"coordinates"`
}
