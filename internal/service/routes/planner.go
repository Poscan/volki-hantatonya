package routes

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"surgut-transit/internal/roadnet"
	"surgut-transit/internal/service/traffic"
	"surgut-transit/pkg/geo"
	"surgut-transit/pkg/osm"
)

const (
	MaxPlannerStops = 25
	plannerDwell    = 15
)

type PlannerStop struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Position geo.Point `json:"position"`
}

type PlannerVisit struct {
	PlannerStop
	RoadPosition geo.Point `json:"roadPosition"`
	Seconds      float64   `json:"seconds"`
}

type TimedRoutePoint struct {
	geo.Point
	Seconds             float64 `json:"seconds"`
	DistanceM           float64 `json:"distanceM"`
	TrafficDelaySeconds float64 `json:"trafficDelaySeconds"`
}

type PlannerSignalWait struct {
	Position    geo.Point `json:"position"`
	FromSeconds float64   `json:"fromSeconds"`
	ToSeconds   float64   `json:"toSeconds"`
}

type PlannerTurnaround struct {
	StopIndex        int     `json:"stopIndex"`
	PathIndex        int     `json:"pathIndex"`
	DistanceM        float64 `json:"distanceM"`
	ArrivalSeconds   float64 `json:"arrivalSeconds"`
	DepartureSeconds float64 `json:"departureSeconds"`
}

type PlannedRoute struct {
	Turnaround          *PlannerTurnaround  `json:"turnaround,omitempty"`
	TrafficEnabled      bool                `json:"trafficEnabled"`
	TrafficDelaySeconds float64             `json:"trafficDelaySeconds"`
	DepartureAt         time.Time           `json:"departureAt"`
	SignalWaits         []PlannerSignalWait `json:"signalWaits"`
	Number              string              `json:"number"`
	Stops               []PlannerVisit      `json:"stops"`
	Path                []TimedRoutePoint   `json:"path"`
	DistanceM           float64             `json:"distanceM"`
	DurationSeconds     float64             `json:"durationSeconds"`
}

type roadAnchor struct {
	point       geo.Point
	enter, exit int32
	step        roadnet.Step
	fraction    float64
	onEdge      bool
}

type plannerStop struct {
	PlannerStop
	anchors []roadAnchor
}

type Planner struct {
	graph      *roadnet.Graph
	maxSpeedMS float64
	stops      []PlannerStop
	lookup     map[string]plannerStop
	edgeStops  map[roadnet.Step][]indexedStop
	nodeStops  map[int32][]PlannerStop
	signals    *SignalMatcher
	traffic    *traffic.RoadProfiles
}

// NewPlanner indexes OSM stops that can be served from the drivable graph.
func NewPlanner(graph *roadnet.Graph, stops []osm.Stop, maxSpeedKMH float64, signals *SignalMatcher, roadTraffic *traffic.RoadProfiles) *Planner {
	if maxSpeedKMH <= 0 {
		maxSpeedKMH = 60
	}
	p := &Planner{
		graph: graph, maxSpeedMS: maxSpeedKMH / 3.6, signals: signals, traffic: roadTraffic,
		edgeStops: make(map[roadnet.Step][]indexedStop), nodeStops: make(map[int32][]PlannerStop),
		stops: make([]PlannerStop, 0, len(stops)), lookup: make(map[string]plannerStop, len(stops)),
	}
	nodes := make(map[int64]int32, len(graph.OSMIDs))
	for i, id := range graph.OSMIDs {
		nodes[id] = int32(i)
	}
	var edges []roadnet.Step
	for from, outgoing := range graph.Out {
		for _, edge := range outgoing {
			edges = append(edges, roadnet.Step{From: int32(from), Edge: edge})
		}
	}
	for _, source := range stops {
		id := strconv.FormatInt(source.ID, 10)
		if _, exists := p.lookup[id]; exists {
			continue
		}
		point := geo.Point{Lat: source.Lat, Lon: source.Lon}
		anchors := p.findAnchors(source, point, nodes, edges)
		if len(anchors) == 0 {
			continue
		}
		name := strings.TrimSpace(source.Name)
		if name == "" {
			name = "Остановка OSM " + id
		}
		stop := PlannerStop{ID: id, Name: name, Position: point}
		p.stops = append(p.stops, stop)
		p.lookup[id] = plannerStop{PlannerStop: stop, anchors: anchors}
		for _, anchor := range anchors {
			if anchor.onEdge {
				p.edgeStops[anchor.step] = append(p.edgeStops[anchor.step], indexedStop{stop: stop, fraction: anchor.fraction})
			} else {
				p.nodeStops[anchor.exit] = append(p.nodeStops[anchor.exit], stop)
			}
		}
	}
	slices.SortFunc(p.stops, func(a, b PlannerStop) int {
		if order := strings.Compare(a.Name, b.Name); order != 0 {
			return order
		}
		return strings.Compare(a.ID, b.ID)
	})
	return p
}

func (p *Planner) findAnchors(stop osm.Stop, point geo.Point, nodes map[int64]int32, edges []roadnet.Step) []roadAnchor {
	if node, found := nodes[stop.ID]; found && stop.Kind == osm.StopPosition {
		return []roadAnchor{{point: p.graph.Points[node], enter: node, exit: node}}
	}
	opts := DefaultOptions()
	bounds := lineBBox([]geo.Point{point}, opts.MaxStopOffsetM)
	bestOffset := math.Inf(1)
	var anchors []roadAnchor
	for _, step := range edges {
		from, to := step.From, step.Edge.To
		a, b := p.graph.Points[from], p.graph.Points[to]
		if max(a.Lat, b.Lat) < bounds.South || min(a.Lat, b.Lat) > bounds.North ||
			max(a.Lon, b.Lon) < bounds.West || min(a.Lon, b.Lon) > bounds.East {
			continue
		}
		start, end := a, b
		if from > to {
			start, end = b, a
		}
		fraction, offset, side := toSegment(start, end, point)
		projected := geo.Lerp(start, end, fraction)
		if from > to {
			fraction, side = 1-fraction, -side
		}
		if offset > opts.MaxStopOffsetM || (stop.Kind == osm.StopPlatform && offset > opts.OnRoadOffsetM && side > 0) {
			continue
		}
		const tolerance = 1e-5
		if offset < bestOffset-tolerance {
			bestOffset = offset
			anchors = anchors[:0]
		}
		if len(anchors) > 0 {
			first := anchors[0]
			if offset > bestOffset+tolerance || from != first.exit || to != first.enter {
				continue
			}
			// Keep one anchor per direction of the same physical segment.
			if len(anchors) == 2 {
				continue
			}
		}
		anchors = append(anchors, roadAnchor{
			point: projected, enter: from, exit: to,
			step: step, fraction: fraction, onEdge: true,
		})
	}
	return anchors
}

func (p *Planner) Stops() []PlannerStop { return slices.Clone(p.stops) }

type routePart struct {
	step            roadnet.Step
	from, to        float64
	length, seconds float64
}

type plannerLeg struct {
	parts   []routePart
	seconds float64
}

func (p *Planner) leg(from, to roadAnchor) (plannerLeg, error) {
	var leg plannerLeg
	add := func(step roadnet.Step, start, end float64) {
		length := (end - start) * step.Edge.Length
		if length <= 0 {
			return
		}
		duration := length / min(step.Edge.SpeedMS, p.maxSpeedMS)
		leg.parts = append(leg.parts, routePart{step: step, from: start, to: end, length: length, seconds: duration})
		leg.seconds += duration
	}
	if from.onEdge && to.onEdge && from.step == to.step && from.fraction <= to.fraction {
		add(from.step, from.fraction, to.fraction)
		return leg, nil
	}
	steps, err := p.graph.FastestPath(from.exit, to.enter, p.maxSpeedMS)
	if err != nil {
		return leg, err
	}
	if from.onEdge {
		add(from.step, from.fraction, 1)
	}
	for _, step := range steps {
		add(step, 0, 1)
	}
	if to.onEdge {
		add(to.step, 0, to.fraction)
	}
	return leg, nil
}

type plannerChoice struct {
	total    float64
	previous int
	leg      plannerLeg
}

// Plan keeps the requested stop order and minimizes travel time across valid approach directions.
func (p *Planner) Plan(number string, ids []string, departure time.Time, useTraffic bool) (PlannedRoute, error) {
	return p.plan(number, ids, departure, useTraffic, false)
}

// PlanRoundTrip uses a shared destination anchor for the turn and independently
// searches the directed road graph for each leg in both directions.
func (p *Planner) PlanRoundTrip(number string, ids []string, departure time.Time, useTraffic bool) (PlannedRoute, error) {
	return p.plan(number, ids, departure, useTraffic, true)
}

func (p *Planner) plan(number string, ids []string, departure time.Time, useTraffic, roundTrip bool) (PlannedRoute, error) {
	number = strings.TrimSpace(number)
	if number == "" || len([]rune(number)) > 32 {
		return PlannedRoute{}, fmt.Errorf("укажите номер рейса длиной до 32 символов")
	}
	if len(ids) < 2 || len(ids) > MaxPlannerStops {
		return PlannedRoute{}, fmt.Errorf("выберите от 2 до %d остановок", MaxPlannerStops)
	}
	stops := make([]plannerStop, len(ids))
	for i, id := range ids {
		stop, found := p.lookup[id]
		if !found {
			return PlannedRoute{}, fmt.Errorf("остановка №%d недоступна для проезда", i+1)
		}
		if i > 0 && id == ids[i-1] {
			return PlannedRoute{}, fmt.Errorf("остановки №%d и №%d совпадают", i, i+1)
		}
		stops[i] = stop
	}
	turnaround := -1
	if roundTrip {
		turnaround = len(stops) - 1
		for i := turnaround - 1; i >= 0; i-- {
			stops = append(stops, stops[i])
		}
	}
	if p.graph.HasTurnRestrictions() {
		return p.planRestricted(number, departure, stops, turnaround, useTraffic)
	}
	choices := make([][]plannerChoice, len(stops))
	choices[0] = make([]plannerChoice, len(stops[0].anchors))
	for i := 1; i < len(stops); i++ {
		choices[i] = make([]plannerChoice, len(stops[i].anchors))
		reachable := false
		for toIndex, to := range stops[i].anchors {
			best := plannerChoice{total: math.Inf(1)}
			for fromIndex, from := range stops[i-1].anchors {
				previous := choices[i-1][fromIndex].total
				if math.IsInf(previous, 1) {
					continue
				}
				leg, err := p.leg(from, to)
				if err == nil && previous+leg.seconds < best.total {
					best = plannerChoice{total: previous + leg.seconds, previous: fromIndex, leg: leg}
				}
			}
			choices[i][toIndex] = best
			reachable = reachable || !math.IsInf(best.total, 1)
		}
		if !reachable {
			if roundTrip && i > turnaround {
				return PlannedRoute{}, fmt.Errorf("нет разрешённого проезда обратно от остановки «%s» до остановки «%s»", stops[i-1].Name, stops[i].Name)
			}
			return PlannedRoute{}, fmt.Errorf("нет разрешённого проезда от остановки «%s» до остановки «%s»", stops[i-1].Name, stops[i].Name)
		}
	}
	last := choices[len(choices)-1]
	best := 0
	for i, choice := range last {
		if choice.total < last[best].total {
			best = i
		}
	}
	if last[best].total <= 0 {
		return PlannedRoute{}, fmt.Errorf("остановки расположены в одной точке дороги")
	}
	return p.assemblePlan(number, departure, stops, choices, best, turnaround, useTraffic && p.traffic.Active()), nil
}

func (p *Planner) planRestricted(number string, departure time.Time, stops []plannerStop, turnaround int, useTraffic bool) (PlannedRoute, error) {
	waypoints := make([][]roadnet.RoadWaypoint, len(stops))
	for i, stop := range stops {
		for _, anchor := range stop.anchors {
			waypoints[i] = append(waypoints[i], roadnet.RoadWaypoint{
				Node: anchor.enter, Step: anchor.step, Fraction: anchor.fraction, OnEdge: anchor.onEdge,
			})
		}
	}
	legs, anchors, err := p.graph.FastestItinerary(waypoints, p.maxSpeedMS)
	if err != nil {
		var unreachable roadnet.UnreachableWaypointError
		if errors.As(err, &unreachable) && unreachable.Index > 0 && unreachable.Index < len(stops) {
			i := unreachable.Index
			if turnaround >= 0 && i > turnaround {
				return PlannedRoute{}, fmt.Errorf("нет разрешённого проезда обратно от остановки «%s» до остановки «%s»", stops[i-1].Name, stops[i].Name)
			}
			return PlannedRoute{}, fmt.Errorf("нет разрешённого проезда от остановки «%s» до остановки «%s»", stops[i-1].Name, stops[i].Name)
		}
		return PlannedRoute{}, err
	}
	var total float64
	choices := make([][]plannerChoice, len(stops))
	choices[0] = make([]plannerChoice, len(stops[0].anchors))
	for i, parts := range legs {
		var leg plannerLeg
		for _, part := range parts {
			length := (part.To - part.From) * part.Step.Edge.Length
			seconds := length / min(part.Step.Edge.SpeedMS, p.maxSpeedMS)
			leg.parts = append(leg.parts, routePart{step: part.Step, from: part.From, to: part.To, length: length, seconds: seconds})
			leg.seconds += seconds
		}
		total += leg.seconds
		choices[i+1] = make([]plannerChoice, len(stops[i+1].anchors))
		choices[i+1][anchors[i+1]] = plannerChoice{leg: leg, previous: anchors[i]}
	}
	if total <= 0 {
		return PlannedRoute{}, fmt.Errorf("остановки расположены в одной точке дороги")
	}
	return p.assemblePlan(number, departure, stops, choices, anchors[len(anchors)-1], turnaround, useTraffic && p.traffic.Active()), nil
}
