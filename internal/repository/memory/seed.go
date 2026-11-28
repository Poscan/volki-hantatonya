package memory

import (
	_ "embed"
	"encoding/json"
	"fmt"

	"surgut-transit/pkg/geo"
)

//go:embed seed.json
var seedJSON []byte

// RouteSeed — описание фейкового маршрута: путевые точки кольца, которые
// привязываются к дорожной сети.
type RouteSeed struct {
	ID        string       `json:"id"`
	Number    string       `json:"number"`
	Color     string       `json:"color"`
	Vehicles  int          `json:"vehicles"`
	Waypoints [][2]float64 `json:"waypoints"`
}

// Points — путевые точки как geo.Point.
func (s RouteSeed) Points() []geo.Point {
	points := make([]geo.Point, 0, len(s.Waypoints))
	for _, w := range s.Waypoints {
		points = append(points, geo.Point{Lat: w[0], Lon: w[1]})
	}

	return points
}

// Seed — начальные данные in-memory хранилища.
type Seed struct {
	PlateRegion string      `json:"plate_region"`
	Routes      []RouteSeed `json:"routes"`
}

// LoadSeed — встроенные в бинарник начальные данные.
func LoadSeed() (*Seed, error) {
	var seed Seed
	if err := json.Unmarshal(seedJSON, &seed); err != nil {
		return nil, fmt.Errorf("seed: %w", err)
	}
	for _, r := range seed.Routes {
		if r.ID == "" || len(r.Waypoints) < 2 {
			return nil, fmt.Errorf("seed: route %q needs id and at least 2 waypoints", r.ID)
		}
	}

	return &seed, nil
}
