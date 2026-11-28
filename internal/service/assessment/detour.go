package assessment

import (
	"fmt"
	"math"
	"time"

	"surgut-transit/internal/roadnet"
	"surgut-transit/pkg/geo"
)

const maxRoadSnapM = 12

// RoadDetour preserves the directed road geometry before GPS sampling and noise.
type RoadDetour struct {
	From time.Time   `json:"from"`
	To   time.Time   `json:"to"`
	Path []geo.Point `json:"path"`
}

// A roadAnchor lies either at a vertex or on a directed edge. from and to
// coincide for vertex anchors, so the routing search can use any incident road.
type roadAnchor struct {
	point    geo.Point
	from, to int32
}

type detourGeometry struct {
	line          geo.Polyline
	firstEdgeFrom geo.Point
}

func applyDetour(graph *roadnet.Graph, planned geo.Polyline, samples []Sample, clearance float64, distances []float64) (detourGeometry, error) {
	if graph == nil {
		return detourGeometry{}, fmt.Errorf("%w: граф отсутствует", ErrNoDetour)
	}
	first, last := &samples[0], &samples[len(samples)-1]
	start, startOK := anchorOnRoad(graph, *first)
	end, endOK := anchorOnRoad(graph, *last)
	if !startOK || !endOK {
		return detourGeometry{}, fmt.Errorf("%w: нет привязки к направленной дороге в пределах %d м", ErrNoDetour, maxRoadSnapM)
	}
	isAway := func(point geo.Point) bool {
		distance, _ := nearest(planned.Points, point)
		return distance > clearance
	}
	steps, err := graph.ShortestPathVia(start.to, end.from, func(node int32) bool {
		point := graph.Points[node]
		return point != start.point && point != end.point && isAway(point)
	})
	if err != nil {
		return detourGeometry{}, fmt.Errorf("%w: нет направленного пути с удалением более %g м", ErrNoDetour, clearance)
	}

	points := make([]geo.Point, 0, len(steps)+4)
	points = append(points, start.point)
	if start.from != start.to {
		points = append(points, graph.Points[start.to])
	}
	for _, step := range steps {
		points = append(points, graph.Points[step.Edge.To])
	}
	if end.from != end.to {
		points = append(points, end.point)
	}
	line := geo.NewPolyline(points)
	// Place an observation at a qualifying vertex. Equal spacing through the
	// whole line can miss a brief excursion between two GPS observations.
	via := 0.0
	for i := 1; i < len(points)-1; i++ {
		if isAway(points[i]) {
			via = line.Cum[i]
			break
		}
	}
	if via <= 0 || via >= line.Length() {
		return detourGeometry{}, ErrNoDetour
	}
	lastIndex := len(samples) - 1
	viaIndex := max(1, min(lastIndex-1, int(math.Round(float64(lastIndex)*via/line.Length()))))
	for i := range samples {
		firstIndex, endIndex := 0, viaIndex
		firstDistance, endDistance := 0.0, via
		if i >= viaIndex {
			firstIndex, endIndex = viaIndex, lastIndex
			firstDistance, endDistance = via, line.Length()
		}
		steps := float64(endIndex - firstIndex)
		legLength := endDistance - firstDistance
		distance := firstDistance + legLength*float64(i-firstIndex)/steps
		samples[i].Position, samples[i].Bearing = line.At(distance)
		if distances != nil {
			distances[i] = distance
		}
		if i > 0 && i < lastIndex {
			samples[i].SpeedKMH = legLength / (steps * SampleInterval.Seconds()) * 3.6
		}
	}
	return detourGeometry{line: line, firstEdgeFrom: graph.Points[start.from]}, nil
}

func anchorOnRoad(graph *roadnet.Graph, sample Sample) (roadAnchor, bool) {
	const vertexSnapM = 1
	const metersPerDegree = 111195.08
	lonScale := metersPerDegree * math.Cos(sample.Position.Lat*math.Pi/180)
	var best roadAnchor
	bestDistance, bestAlignment := math.Inf(1), 0.0
	for from, edges := range graph.Out {
		a := graph.Points[from]
		for _, edge := range edges {
			b := graph.Points[edge.To]
			ax := (a.Lon - sample.Position.Lon) * lonScale
			ay := (a.Lat - sample.Position.Lat) * metersPerDegree
			dx, dy := (b.Lon-a.Lon)*lonScale, (b.Lat-a.Lat)*metersPerDegree
			length := dx*dx + dy*dy
			if length == 0 {
				continue
			}
			fraction := max(0, min(1, -(ax*dx+ay*dy)/length))
			if distance := math.Hypot(ax+fraction*dx, ay+fraction*dy); distance > maxRoadSnapM {
				continue
			}
			anchor := roadAnchor{point: geo.Lerp(a, b, fraction), from: int32(from), to: edge.To}
			alignment := math.Cos((geo.Bearing(a, b) - sample.Bearing) * math.Pi / 180)
			switch {
			case geo.Distance(anchor.point, a) <= vertexSnapM:
				anchor = roadAnchor{point: a, from: int32(from), to: int32(from)}
			case geo.Distance(anchor.point, b) <= vertexSnapM:
				anchor = roadAnchor{point: b, from: edge.To, to: edge.To}
			case alignment <= 0:
				continue
			}

			distance := geo.Distance(anchor.point, sample.Position)
			if distance <= maxRoadSnapM && (distance < bestDistance || (distance == bestDistance && alignment > bestAlignment)) {
				best, bestDistance, bestAlignment = anchor, distance, alignment
			}
		}
	}
	return best, bestDistance <= maxRoadSnapM
}
