package simulator

import (
	"math/rand/v2"

	"surgut-transit/internal/algo/assessment"
	"surgut-transit/internal/algo/roadnet"
	roadmodel "surgut-transit/internal/model/road"
	routemodel "surgut-transit/internal/model/route"
	"surgut-transit/pkg/geo"
)

const (
	detourStopMarginM   = 60
	detourMinSectionM   = 200
	detourMaxLengthM    = 4000
	detourFarDistanceM  = 150
	detourMinFarLengthM = 200
	detoursPerRoute     = 3
	detourEdgeM         = 150
	detourTouchM        = 120
)

type detourRoute struct {
	route         *routemodel.Route
	fromDistanceM float64
	toDistanceM   float64
	lengthM       float64
	maxDistanceM  float64
	street        string
	skippedStops  []string
}

type detourSection struct {
	from, to int
}

func (d detourRoute) plannedDistance(driven float64) float64 {
	end := d.fromDistanceM + d.lengthM
	switch {
	case driven <= d.fromDistanceM:
		return driven
	case driven < end:
		return d.fromDistanceM + (driven-d.fromDistanceM)/d.lengthM*(d.toDistanceM-d.fromDistanceM)
	default:
		return driven - d.lengthM + d.toDistanceM - d.fromDistanceM
	}
}

type busRoads struct {
	graph      *roadnet.Graph
	nodes      map[int64]int32
	incoming   [][]int32
	maxSpeedMS float64
}

func newBusRoads(graph *roadnet.Graph, maxSpeedMS float64) busRoads {
	nodes := make(map[int64]int32, len(graph.OSMIDs))
	for i, id := range graph.OSMIDs {
		nodes[id] = int32(i)
	}
	incoming := make([][]int32, len(graph.Out))
	for from, edges := range graph.Out {
		for _, edge := range edges {
			incoming[edge.To] = append(incoming[edge.To], int32(from))
		}
	}
	return busRoads{graph: graph, nodes: nodes, incoming: incoming, maxSpeedMS: maxSpeedMS}
}

func (roads busRoads) detours(route *routemodel.Route, random *rand.Rand) []detourRoute {
	if len(route.SegmentRoads) != len(route.Line.Points)-1 {
		return nil
	}
	sections := detourSections(route)
	detours := make([]detourRoute, 0, detoursPerRoute)
	for _, i := range random.Perm(len(sections)) {
		detour, ok := roads.detour(route, sections[i])
		if !ok {
			continue
		}
		detours = append(detours, detour)
		if len(detours) == detoursPerRoute {
			break
		}
	}
	return detours
}

func detourSections(route *routemodel.Route) []detourSection {
	sections := make([]detourSection, 0, len(route.Stops))
	cum := route.Line.Cum
	for i := 1; i < len(route.Stops); i++ {
		after := route.Stops[i-1].Distance + detourStopMarginM
		before := route.Stops[i].Distance - detourStopMarginM
		from, to := -1, -1
		for node := range cum {
			if from < 0 && cum[node] >= after {
				from = node
			}
			if cum[node] <= before {
				to = node
			}
		}
		if from > 0 && to < len(cum)-1 && to > from && cum[to]-cum[from] >= detourMinSectionM {
			sections = append(sections, detourSection{from: from, to: to})
		}
	}
	return sections
}

func (roads busRoads) detour(route *routemodel.Route, section detourSection) (detourRoute, bool) {
	section, ok := roads.widened(route, section)
	if !ok {
		return detourRoute{}, false
	}
	closed, ok := roads.closedSection(route, section)
	if !ok {
		return detourRoute{}, false
	}
	start, _ := roads.routeNode(route, section.from)
	end, _ := roads.routeNode(route, section.to)
	waypoints := [][]roadnet.RoadWaypoint{{{Node: start}}, {{Node: end}}}
	legs, _, err := roads.graph.FastestItineraryAvoiding(waypoints, roads.maxSpeedMS, closed)
	if err != nil || len(legs) != 1 || len(legs[0]) == 0 {
		return detourRoute{}, false
	}
	steps := make([]roadnet.Step, 0, len(legs[0]))
	for _, part := range legs[0] {
		steps = append(steps, part.Step)
	}
	detour := detourAlong(route, section, roads.graph, steps)
	return detour, isVisibleDetour(route, detour, section.from, len(steps)) &&
		!touchesOtherRouteParts(route, detour, section, len(steps))
}

func (roads busRoads) widened(route *routemodel.Route, section detourSection) (detourSection, bool) {
	last := len(route.Line.Points) - 2
	for section.from > 1 && !roads.isBranch(route, section.from, roads.exits) {
		section.from--
	}
	for section.to < last && !roads.isBranch(route, section.to, roads.entries) {
		section.to++
	}
	if !roads.isBranch(route, section.from, roads.exits) || !roads.isBranch(route, section.to, roads.entries) {
		return section, false
	}
	return section, true
}

func (roads busRoads) isBranch(route *routemodel.Route, point int, neighbours func(int32) []int32) bool {
	node, ok := roads.routeNode(route, point)
	if !ok {
		return false
	}
	back, _ := roads.routeNode(route, point-1)
	ahead, _ := roads.routeNode(route, point+1)
	for _, other := range neighbours(node) {
		if other != back && other != ahead {
			return true
		}
	}
	return false
}

func (roads busRoads) exits(node int32) []int32 {
	exits := make([]int32, 0, len(roads.graph.Out[node]))
	for _, edge := range roads.graph.Out[node] {
		exits = append(exits, edge.To)
	}
	return exits
}

func (roads busRoads) entries(node int32) []int32 {
	return roads.incoming[node]
}

func (roads busRoads) routeNode(route *routemodel.Route, point int) (int32, bool) {
	if point < len(route.SegmentRoads) {
		node, ok := roads.nodes[route.SegmentRoads[point].ID.From]
		return node, ok
	}
	node, ok := roads.nodes[route.SegmentRoads[point-1].ID.To]
	return node, ok
}

func (roads busRoads) closedSection(route *routemodel.Route, section detourSection) (roadnet.ClosedRoads, bool) {
	closed := roads.againstRoute(route)
	for segment := section.from; segment < section.to; segment++ {
		step, ok := roads.step(route.SegmentRoads[segment])
		if !ok {
			return nil, false
		}
		closed.Add(roads.graph.BothDirections(step))
	}
	for _, segment := range []int{section.from - 1, section.to} {
		step, ok := roads.step(route.SegmentRoads[segment])
		if !ok {
			return nil, false
		}
		closed.Add(roads.graph.BothDirections(step)[1:])
	}
	return closed, true
}

func (roads busRoads) againstRoute(route *routemodel.Route) roadnet.ClosedRoads {
	along := make(map[roadnet.Step]bool, len(route.SegmentRoads))
	for _, road := range route.SegmentRoads {
		if step, ok := roads.step(road); ok {
			along[step] = true
		}
	}
	against := roadnet.ClosedRoads{}
	for step := range along {
		for _, reverse := range roads.graph.BothDirections(step)[1:] {
			if !along[reverse] {
				against[reverse] = true
			}
		}
	}
	return against
}

func (roads busRoads) step(road roadmodel.RoadEdge) (roadnet.Step, bool) {
	from, ok := roads.nodes[road.ID.From]
	if !ok {
		return roadnet.Step{}, false
	}
	to, ok := roads.nodes[road.ID.To]
	if !ok {
		return roadnet.Step{}, false
	}
	for _, edge := range roads.graph.Out[from] {
		if edge.To == to && roads.graph.WayIDs[edge.Way] == road.ID.Way {
			return roadnet.Step{From: from, Edge: edge}, true
		}
	}
	return roadnet.Step{}, false
}

func detourAlong(route *routemodel.Route, section detourSection, graph *roadnet.Graph, steps []roadnet.Step) detourRoute {
	line := route.Line
	size := len(line.Points) - (section.to - section.from) + len(steps)
	points := make([]geo.Point, 0, size)
	speeds := make([]float64, 0, size)
	streets := make([]string, 0, size)
	roads := make([]roadmodel.RoadEdge, 0, size)

	points = append(points, line.Points[:section.from+1]...)
	speeds = append(speeds, route.SegmentSpeedMS[:section.from]...)
	streets = append(streets, route.SegmentStreet[:section.from]...)
	roads = append(roads, route.SegmentRoads[:section.from]...)
	for _, step := range steps {
		points = append(points, graph.Points[step.Edge.To])
		speeds = append(speeds, step.Edge.SpeedMS)
		streets = append(streets, graph.WayNames[step.Edge.Way])
		roads = append(roads, graph.RoadEdge(step))
	}
	points = append(points, line.Points[section.to+1:]...)
	speeds = append(speeds, route.SegmentSpeedMS[section.to:]...)
	streets = append(streets, route.SegmentStreet[section.to:]...)
	roads = append(roads, route.SegmentRoads[section.to:]...)

	driven := *route
	driven.ID = route.ID + "-detour"
	driven.Line = geo.NewPolyline(points)
	driven.SegmentSpeedMS = speeds
	driven.SegmentStreet = streets
	driven.SegmentRoads = roads

	fromDistance, toDistance := line.Cum[section.from], line.Cum[section.to]
	length := driven.Line.Cum[section.from+len(steps)] - fromDistance
	shift := length - (toDistance - fromDistance)
	driven.Stops = shiftedStops(route.Stops, fromDistance, toDistance, shift)
	driven.Signals = shiftedSignals(route.Signals, fromDistance, toDistance, shift)

	return detourRoute{
		route: &driven, fromDistanceM: fromDistance, toDistanceM: toDistance, lengthM: length,
		maxDistanceM: farthestFromRoute(route, points[section.from:section.from+len(steps)+1]),
		street:       sectionStreet(route, section),
		skippedStops: skippedStops(route.Stops, fromDistance, toDistance),
	}
}

func shiftedStops(stops []routemodel.Stop, from, to, shift float64) []routemodel.Stop {
	shifted := make([]routemodel.Stop, 0, len(stops))
	for _, stop := range stops {
		switch {
		case stop.Distance <= from:
		case stop.Distance >= to:
			stop.Distance += shift
		default:
			continue
		}
		shifted = append(shifted, stop)
	}
	return shifted
}

func skippedStops(stops []routemodel.Stop, from, to float64) []string {
	var skipped []string
	for _, stop := range stops {
		if stop.Distance > from && stop.Distance < to {
			skipped = append(skipped, stop.Name)
		}
	}
	return skipped
}

func shiftedSignals(signals []routemodel.SignalPass, from, to, shift float64) []routemodel.SignalPass {
	shifted := make([]routemodel.SignalPass, 0, len(signals))
	for _, signal := range signals {
		switch {
		case signal.Distance < from:
		case signal.Distance >= to:
			signal.Distance += shift
		default:
			continue
		}
		shifted = append(shifted, signal)
	}
	return shifted
}

func farthestFromRoute(route *routemodel.Route, points []geo.Point) float64 {
	farthest := 0.0
	for _, point := range points {
		farthest = max(farthest, assessment.DistanceToRoute(route.Line.Points, point))
	}
	return farthest
}

func sectionStreet(route *routemodel.Route, section detourSection) string {
	for segment := section.from; segment < section.to; segment++ {
		if route.SegmentStreet[segment] != "" {
			return route.SegmentStreet[segment]
		}
	}
	return ""
}

func isVisibleDetour(route *routemodel.Route, detour detourRoute, first, segments int) bool {
	if detour.lengthM > detourMaxLengthM || detour.maxDistanceM < detourFarDistanceM {
		return false
	}
	points := detour.route.Line.Points
	cum := detour.route.Line.Cum
	farLength := 0.0
	for i := first; i < first+segments; i++ {
		middle := geo.Lerp(points[i], points[i+1], 0.5)
		if assessment.DistanceToRoute(route.Line.Points, middle) > detourFarDistanceM {
			farLength += cum[i+1] - cum[i]
		}
	}
	return farLength >= detourMinFarLengthM
}

func touchesOtherRouteParts(route *routemodel.Route, detour detourRoute, section detourSection, segments int) bool {
	before := route.Line.Points[:section.from+1]
	after := route.Line.Points[section.to:]
	cum := detour.route.Line.Cum
	start := cum[section.from]
	end := cum[section.from+segments]
	for i := section.from + 1; i < section.from+segments; i++ {
		if cum[i]-start < detourEdgeM || end-cum[i] < detourEdgeM {
			continue
		}
		point := detour.route.Line.Points[i]
		if assessment.DistanceToRoute(before, point) < detourTouchM || assessment.DistanceToRoute(after, point) < detourTouchM {
			return true
		}
	}
	return false
}
