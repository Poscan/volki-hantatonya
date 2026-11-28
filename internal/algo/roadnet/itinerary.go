package roadnet

import (
	"cmp"
	"container/heap"
	"fmt"
	"math"
	"slices"

	"surgut-transit/pkg/geo"
)

// RoadWaypoint is a road node or an exact position on a directed edge.
type RoadWaypoint struct {
	Node     int32
	Step     Step
	Fraction float64
	OnEdge   bool
}

// RoadPart describes an uninterrupted portion of a directed road edge.
type RoadPart struct {
	Step     Step
	From, To float64
}

// UnreachableWaypointError identifies the first planned visit without a legal approach.
type UnreachableWaypointError struct{ Index int }

func (e UnreachableWaypointError) Error() string {
	return fmt.Sprintf("roadnet: waypoint %d is unreachable", e.Index)
}

func (e UnreachableWaypointError) Unwrap() error { return ErrNoPath }

type itineraryLink struct {
	to   int32
	part RoadPart
}

type itineraryStop struct {
	point    geo.Point
	outgoing itineraryLink
}

type itineraryState struct {
	node int32
	next int
	turn int
}

type itineraryRecord struct {
	state       itineraryState
	distance    float64
	priority    float64
	previous    int
	arrivalLink RoadPart
}

type itineraryGraph struct {
	base      *Graph
	virtual   []itineraryStop
	entry     map[Step]itineraryLink
	waypoints []map[int32]int
	closed    ClosedRoads
}

// FastestItinerary searches all ordered waypoints as one continuous route.
// Incoming turn state stays active when a vehicle stops or begins its return.
func (g *Graph) FastestItinerary(stops [][]RoadWaypoint, maxSpeedMS float64) ([][]RoadPart, []int, error) {
	return g.FastestItineraryAvoiding(stops, maxSpeedMS, nil)
}

func (g *Graph) FastestItineraryAvoiding(stops [][]RoadWaypoint, maxSpeedMS float64, closed ClosedRoads) ([][]RoadPart, []int, error) {
	if len(stops) < 2 || maxSpeedMS <= 0 {
		return nil, nil, ErrNoPath
	}
	graph := g.splitItinerary(stops)
	graph.closed = closed
	return graph.search(maxSpeedMS)
}

func (g *Graph) splitItinerary(stops [][]RoadWaypoint) itineraryGraph {
	graph := itineraryGraph{
		base: g, entry: make(map[Step]itineraryLink), waypoints: make([]map[int32]int, len(stops)),
	}
	type edgeStop struct {
		stop, index int
		fraction    float64
	}
	byEdge := make(map[Step][]edgeStop)
	for i, options := range stops {
		graph.waypoints[i] = make(map[int32]int, len(options))
		for j, option := range options {
			if option.OnEdge {
				byEdge[option.Step] = append(byEdge[option.Step], edgeStop{i, j, option.Fraction})
			} else {
				graph.waypoints[i][option.Node] = j
			}
		}
	}
	steps := make([]Step, 0, len(byEdge))
	for step := range byEdge {
		steps = append(steps, step)
	}
	slices.SortFunc(steps, func(a, b Step) int {
		if order := cmp.Compare(a.From, b.From); order != 0 {
			return order
		}
		if order := cmp.Compare(a.Edge.To, b.Edge.To); order != 0 {
			return order
		}
		return cmp.Compare(a.Edge.Way, b.Edge.Way)
	})
	for _, step := range steps {
		positions := byEdge[step]
		slices.SortFunc(positions, func(a, b edgeStop) int { return cmp.Compare(a.fraction, b.fraction) })
		var previous RoadPart
		var last int32 = -1
		for _, position := range positions {
			if last >= 0 && position.fraction == previous.To {
				graph.waypoints[position.stop][last] = position.index
				continue
			}
			id := int32(len(g.Points) + len(graph.virtual))
			point := geo.Lerp(g.Points[step.From], g.Points[step.Edge.To], position.fraction)
			part := RoadPart{Step: step, From: previous.To, To: position.fraction}
			link := itineraryLink{to: id, part: part}
			if last < 0 {
				graph.entry[step] = link
			} else {
				graph.virtual[last-int32(len(g.Points))].outgoing = link
			}
			graph.virtual = append(graph.virtual, itineraryStop{point: point})
			graph.waypoints[position.stop][id] = position.index
			last = id
			previous = part
		}
		graph.virtual[last-int32(len(g.Points))].outgoing = itineraryLink{
			to: step.Edge.To, part: RoadPart{Step: step, From: previous.To, To: 1},
		}
	}
	return graph
}

func (g itineraryGraph) virtualStop(node int32) *itineraryStop {
	index := node - int32(len(g.base.Points))
	if index < 0 {
		return nil
	}
	return &g.virtual[index]
}

func (g itineraryGraph) point(node int32) geo.Point {
	if stop := g.virtualStop(node); stop != nil {
		return stop.point
	}
	return g.base.Points[node]
}

func (g itineraryGraph) reach(node int32, next int) int {
	for next < len(g.waypoints) {
		if _, matched := g.waypoints[next][node]; !matched {
			break
		}
		next++
	}
	return next
}

func (g itineraryGraph) search(maxSpeedMS float64) ([][]RoadPart, []int, error) {
	remaining := make([]float64, len(g.waypoints))
	for i := len(remaining) - 2; i >= 0; i-- {
		distance := math.Inf(1)
		for a := range g.waypoints[i] {
			for b := range g.waypoints[i+1] {
				distance = min(distance, geo.Distance(g.point(a), g.point(b)))
			}
		}
		remaining[i] = remaining[i+1] + distance
	}
	heuristic := func(state itineraryState) float64 {
		if state.next == len(g.waypoints) {
			return 0
		}
		distance := math.Inf(1)
		for target := range g.waypoints[state.next] {
			distance = min(distance, geo.Distance(g.point(state.node), g.point(target)))
		}
		// A small margin covers interpolation on an edge in latitude/longitude.
		return .99 * (distance + remaining[state.next]) / maxSpeedMS
	}
	ids := make(map[itineraryState]int)
	var records []itineraryRecord
	pending := &queue{}
	add := func(state itineraryState, distance float64, previous int, part RoadPart) {
		id, found := ids[state]
		if found && distance >= records[id].distance {
			return
		}
		if !found {
			id = len(records)
			ids[state] = id
			records = append(records, itineraryRecord{})
		}
		priority := distance + heuristic(state)
		records[id] = itineraryRecord{state: state, distance: distance, priority: priority, previous: previous, arrivalLink: part}
		heap.Push(pending, item{node: id, dist: priority})
	}
	starts := make([]int32, 0, len(g.waypoints[0]))
	for start := range g.waypoints[0] {
		starts = append(starts, start)
	}
	slices.Sort(starts)
	for _, start := range starts {
		turn := 0
		if from := g.virtualStop(start); from != nil {
			turn, _ = g.base.turns.advance(0, from.outgoing.part.Step)
		}
		add(itineraryState{node: start, next: g.reach(start, 1), turn: turn}, 0, -1, RoadPart{})
	}
	farthest := 1
	for pending.Len() > 0 {
		work := heap.Pop(pending).(item)
		record := records[work.node]
		if work.dist > record.priority {
			continue
		}
		state := record.state
		if state.next == len(g.waypoints) {
			parts, choices := g.trace(records, work.node)
			return parts, choices, nil
		}
		farthest = max(farthest, state.next)
		addLink := func(link itineraryLink, turn int) {
			part := link.part
			seconds := (part.To - part.From) * part.Step.Edge.Length / min(part.Step.Edge.SpeedMS, maxSpeedMS)
			if math.IsNaN(seconds) || math.IsInf(seconds, 0) {
				return
			}
			add(itineraryState{node: link.to, next: g.reach(link.to, state.next), turn: turn}, record.distance+seconds, work.node, part)
		}
		if stop := g.virtualStop(state.node); stop != nil {
			addLink(stop.outgoing, state.turn)
			continue
		}
		for _, edge := range g.base.Out[state.node] {
			step := Step{From: state.node, Edge: edge}
			if g.closed[step] {
				continue
			}
			turn, allowed := g.base.turns.advance(state.turn, step)
			if !allowed {
				continue
			}
			link, split := g.entry[step]
			if !split {
				link = itineraryLink{to: edge.To, part: RoadPart{Step: step, To: 1}}
			}
			addLink(link, turn)
		}
	}
	return nil, nil, UnreachableWaypointError{Index: farthest}
}

func (g itineraryGraph) trace(records []itineraryRecord, goal int) ([][]RoadPart, []int) {
	var sequence []int
	for index := goal; index >= 0; index = records[index].previous {
		sequence = append(sequence, index)
	}
	slices.Reverse(sequence)
	result := make([][]RoadPart, len(g.waypoints)-1)
	choices := make([]int, len(g.waypoints))
	reached := 0
	for _, index := range sequence {
		record := records[index]
		if record.previous >= 0 && record.arrivalLink.To > record.arrivalLink.From {
			result[reached-1] = append(result[reached-1], record.arrivalLink)
		}
		for reached < record.state.next {
			choices[reached] = g.waypoints[reached][record.state.node]
			reached++
		}
	}
	return result, choices
}
