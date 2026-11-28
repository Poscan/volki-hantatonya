package route

import "surgut-transit/pkg/geo"

// RouteSeed — описание запасного маршрута: путевые точки кольца, которые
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
