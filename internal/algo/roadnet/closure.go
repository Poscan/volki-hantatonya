package roadnet

import (
	"math"

	"surgut-transit/pkg/geo"
)

type ClosedRoads map[Step]bool

type RoadPosition struct {
	Step     Step
	Fraction float64
	Point    geo.Point
}

func (g *Graph) NearestRoad(p geo.Point) (RoadPosition, float64) {
	var best RoadPosition
	bestOffset := math.Inf(1)
	for from, edges := range g.Out {
		a := g.Points[from]
		for _, edge := range edges {
			b := g.Points[edge.To]
			fraction, offset, _ := geo.ProjectToSegment(a, b, p)
			if offset < bestOffset {
				bestOffset = offset
				best = RoadPosition{Step: Step{From: int32(from), Edge: edge}, Fraction: fraction, Point: geo.Lerp(a, b, fraction)}
			}
		}
	}
	return best, bestOffset
}

func (g *Graph) BothDirections(step Step) []Step {
	steps := []Step{step}
	for _, edge := range g.Out[step.Edge.To] {
		if edge.To == step.From && edge.Way == step.Edge.Way {
			steps = append(steps, Step{From: step.Edge.To, Edge: edge})
		}
	}
	return steps
}

func (closed ClosedRoads) Add(steps []Step) {
	for _, step := range steps {
		closed[step] = true
	}
}
