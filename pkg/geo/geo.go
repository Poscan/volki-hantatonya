// Package geo — расстояния и направления на сфере для координат WGS84.
package geo

import "math"

const earthRadiusM = 6371008.8

// Point — точка WGS84 в градусах.
type Point struct {
	Lat float64 `json:"lat"`
	Lon float64 `json:"lon"`
}

func rad(deg float64) float64 { return deg * math.Pi / 180 }
func deg(rad float64) float64 { return rad * 180 / math.Pi }

// Distance — расстояние по большому кругу в метрах (haversine).
func Distance(a, b Point) float64 {
	dLat := rad(b.Lat - a.Lat)
	dLon := rad(b.Lon - a.Lon)
	h := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(rad(a.Lat))*math.Cos(rad(b.Lat))*math.Sin(dLon/2)*math.Sin(dLon/2)

	return 2 * earthRadiusM * math.Asin(math.Min(1, math.Sqrt(h)))
}

// Bearing — азимут из a в b в градусах [0, 360): 0 — север, 90 — восток.
func Bearing(a, b Point) float64 {
	lat1, lat2 := rad(a.Lat), rad(b.Lat)
	dLon := rad(b.Lon - a.Lon)
	y := math.Sin(dLon) * math.Cos(lat2)
	x := math.Cos(lat1)*math.Sin(lat2) - math.Sin(lat1)*math.Cos(lat2)*math.Cos(dLon)

	return math.Mod(deg(math.Atan2(y, x))+360, 360)
}

// Lerp — точка на отрезке ab в доле t ∈ [0, 1]. На отрезках улиц (десятки
// метров) линейная интерполяция координат неотличима от геодезической.
func Lerp(a, b Point, t float64) Point {
	return Point{Lat: a.Lat + (b.Lat-a.Lat)*t, Lon: a.Lon + (b.Lon-a.Lon)*t}
}

// BBox — прямоугольник south, west, north, east.
type BBox struct {
	South float64 `yaml:"south"`
	West  float64 `yaml:"west"`
	North float64 `yaml:"north"`
	East  float64 `yaml:"east"`
}

func (b BBox) Valid() bool {
	return b.South < b.North && b.West < b.East &&
		b.South >= -90 && b.North <= 90 && b.West >= -180 && b.East <= 180
}

func (b BBox) Contains(p Point) bool {
	return p.Lat >= b.South && p.Lat <= b.North && p.Lon >= b.West && p.Lon <= b.East
}

// Polyline — ломаная с накопленными длинами для поиска точки по пробегу.
type Polyline struct {
	Points []Point
	// Cum[i] — расстояние от начала до Points[i], м
	Cum []float64
}

func NewPolyline(points []Point) Polyline {
	cum := make([]float64, len(points))
	for i := 1; i < len(points); i++ {
		cum[i] = cum[i-1] + Distance(points[i-1], points[i])
	}

	return Polyline{Points: points, Cum: cum}
}

// Length — длина ломаной, м.
func (p Polyline) Length() float64 {
	if len(p.Cum) == 0 {
		return 0
	}

	return p.Cum[len(p.Cum)-1]
}

// Segment — индекс отрезка [i, i+1], на котором лежит пробег d.
func (p Polyline) Segment(d float64) int {
	n := len(p.Points)
	if n < 2 || d <= 0 {
		return 0
	}
	if d >= p.Length() {
		return n - 2
	}
	// бинарный поиск последней точки с Cum <= d
	lo, hi := 0, n-1
	for lo < hi-1 {
		mid := (lo + hi) / 2
		if p.Cum[mid] <= d {
			lo = mid
		} else {
			hi = mid
		}
	}

	return lo
}

// At — точка и азимут движения на пробеге d от начала.
func (p Polyline) At(d float64) (Point, float64) {
	if len(p.Points) == 0 {
		return Point{}, 0
	}
	if len(p.Points) == 1 {
		return p.Points[0], 0
	}
	i := p.Segment(d)
	a, b := p.Points[i], p.Points[i+1]
	segLen := p.Cum[i+1] - p.Cum[i]
	t := 0.0
	if segLen > 0 {
		t = math.Max(0, math.Min(1, (d-p.Cum[i])/segLen))
	}

	return Lerp(a, b, t), Bearing(a, b)
}

// ProjectToSegment — проекция p на отрезок a→b в локальной плоской системе:
// доля t ∈ [0,1], расстояние до отрезка, м, и сторона (>0 слева, <0 справа).
func ProjectToSegment(a, b, p Point) (t, offset, side float64) {
	k := math.Cos(rad(a.Lat))
	toXY := func(q Point) (float64, float64) {
		return rad(q.Lon-a.Lon) * earthRadiusM * k, rad(q.Lat-a.Lat) * earthRadiusM
	}
	bx, by := toXY(b)
	px, py := toXY(p)

	if l2 := bx*bx + by*by; l2 > 0 {
		t = math.Max(0, math.Min(1, (px*bx+py*by)/l2))
	}
	dx, dy := px-t*bx, py-t*by

	return t, math.Hypot(dx, dy), bx*py - by*px
}

// LineBBox — рамка точек с запасом marginM: быстрый отсев далёких объектов.
func LineBBox(pts []Point, marginM float64) BBox {
	b := BBox{South: pts[0].Lat, North: pts[0].Lat, West: pts[0].Lon, East: pts[0].Lon}
	for _, p := range pts {
		b.South, b.North = math.Min(b.South, p.Lat), math.Max(b.North, p.Lat)
		b.West, b.East = math.Min(b.West, p.Lon), math.Max(b.East, p.Lon)
	}
	dLat := deg(marginM / earthRadiusM)
	dLon := dLat / math.Cos(rad(b.South))

	return BBox{South: b.South - dLat, North: b.North + dLat, West: b.West - dLon, East: b.East + dLon}
}
