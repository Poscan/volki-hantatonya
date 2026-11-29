package planner

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"surgut-transit/internal/error/planner/domain"
	plannermodel "surgut-transit/internal/model/planner"
	routesvc "surgut-transit/internal/service/route"

	"surgut-transit/internal/algo/roadnet"
	"surgut-transit/internal/client/osm"
	"surgut-transit/internal/service/traffic"
	"surgut-transit/pkg/geo"
)

const (
	MaxStops           = 25
	MinBuses           = 1
	MaxBuses           = 10
	MinIntervalSeconds = 1
	MaxIntervalSeconds = 3600
	plannerDwell       = 15
)

type roadAnchor struct {
	point       geo.Point
	enter, exit int32
	step        roadnet.Step
	fraction    float64
	onEdge      bool
}

type plannerStop struct {
	plannermodel.Stop
	anchors []roadAnchor
}

type Service struct {
	graph      *roadnet.Graph
	maxSpeedMS float64
	stops      []plannermodel.Stop
	lookup     map[string]plannerStop
	edgeStops  map[roadnet.Step][]indexedStop
	nodeStops  map[int32][]plannermodel.Stop
	signals    *routesvc.SignalMatcher
	traffic    *traffic.RoadProfiles
	// turnsAvailable — в снимке OSM есть запреты поворотов
	turnsAvailable bool
}

// surgut — часовой пояс Сургута (UTC+5)
var surgut = time.FixedZone("Сургут", 5*60*60)

// NewService indexes OSM stops that can be served from the drivable graph.
// turnsAvailable — в снимке OSM есть запреты поворотов: без них рейсы не строятся.
func NewService(graph *roadnet.Graph, stops []osm.Stop, maxSpeedKMH float64, signals *routesvc.SignalMatcher, roadTraffic *traffic.RoadProfiles, turnsAvailable bool) *Service {
	if maxSpeedKMH <= 0 {
		maxSpeedKMH = 60
	}
	p := &Service{
		graph: graph, maxSpeedMS: maxSpeedKMH / 3.6, signals: signals, traffic: roadTraffic, turnsAvailable: turnsAvailable,
		edgeStops: make(map[roadnet.Step][]indexedStop), nodeStops: make(map[int32][]plannermodel.Stop),
		stops: make([]plannermodel.Stop, 0, len(stops)), lookup: make(map[string]plannerStop, len(stops)),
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
		stop := plannermodel.Stop{ID: id, Name: name, Position: point}
		p.stops = append(p.stops, stop)
		p.lookup[id] = plannerStop{Stop: stop, anchors: anchors}
		for _, anchor := range anchors {
			if anchor.onEdge {
				p.edgeStops[anchor.step] = append(p.edgeStops[anchor.step], indexedStop{stop: stop, fraction: anchor.fraction})
			} else {
				p.nodeStops[anchor.exit] = append(p.nodeStops[anchor.exit], stop)
			}
		}
	}
	slices.SortFunc(p.stops, func(a, b plannermodel.Stop) int {
		if order := strings.Compare(a.Name, b.Name); order != 0 {
			return order
		}
		return strings.Compare(a.ID, b.ID)
	})
	return p
}

func (p *Service) findAnchors(stop osm.Stop, point geo.Point, nodes map[int64]int32, edges []roadnet.Step) []roadAnchor {
	if node, found := nodes[stop.ID]; found && stop.Kind == osm.StopPosition {
		return []roadAnchor{{point: p.graph.Points[node], enter: node, exit: node}}
	}
	opts := routesvc.DefaultOptions()
	bounds := geo.LineBBox([]geo.Point{point}, opts.MaxStopOffsetM)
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
		fraction, offset, side := geo.ProjectToSegment(start, end, point)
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

func (p *Service) Stops() []plannermodel.Stop { return slices.Clone(p.stops) }

type routePart struct {
	step            roadnet.Step
	from, to        float64
	length, seconds float64
}

type plannerLeg struct {
	parts   []routePart
	seconds float64
}

func (p *Service) leg(from, to roadAnchor) (plannerLeg, error) {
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
func (p *Service) Plan(number string, ids []string, departure time.Time, useTraffic bool) (plannermodel.PlannedRoute, error) {
	routes, err := p.plan(number, ids, []time.Time{departure}, useTraffic, false, nil)
	if err != nil {
		return plannermodel.PlannedRoute{}, err
	}
	return routes[0], nil
}

// PlanRoundTrip uses a shared destination anchor for the turn and independently
// searches the directed road graph for each leg in both directions.
// departureAt == nil — сегодня в 08:00 по Сургуту.
func (p *Service) PlanRoundTrip(number string, ids []string, departureAt *time.Time, useTraffic bool, closures []plannermodel.Closure) (plannermodel.PlannedRoute, error) {
	convoy, err := p.PlanConvoy(number, ids, departureAt, useTraffic, closures, 1, 0)
	if err != nil {
		return plannermodel.PlannedRoute{}, err
	}
	return convoy.PlannedRoute, nil
}

func (p *Service) PlanConvoy(number string, ids []string, departureAt *time.Time, useTraffic bool, closures []plannermodel.Closure, buses int, intervalSeconds float64) (plannermodel.Convoy, error) {
	if !p.turnsAvailable {
		return plannermodel.Convoy{}, domain.NewTurnRestrictionsUnavailableError()
	}
	if err := validConvoy(buses, intervalSeconds); err != nil {
		return plannermodel.Convoy{}, err
	}
	routes, err := p.plan(number, ids, convoyDepartures(departureAt, buses, intervalSeconds), useTraffic, true, closures)
	if err != nil {
		return plannermodel.Convoy{}, err
	}
	return plannermodel.Convoy{PlannedRoute: routes[0], Followers: routes[1:], IntervalSeconds: intervalSeconds}, nil
}

func validConvoy(buses int, intervalSeconds float64) error {
	if buses < MinBuses || buses > MaxBuses {
		return domain.NewPlanRejectedError(fmt.Sprintf("количество автобусов - от %d до %d", MinBuses, MaxBuses))
	}
	if buses > 1 && (math.IsNaN(intervalSeconds) || intervalSeconds < MinIntervalSeconds || intervalSeconds > MaxIntervalSeconds) {
		return domain.NewPlanRejectedError(fmt.Sprintf("интервал между автобусами - от %d до %d секунд", MinIntervalSeconds, MaxIntervalSeconds))
	}
	return nil
}

func convoyDepartures(departureAt *time.Time, buses int, intervalSeconds float64) []time.Time {
	today := time.Now().In(surgut)
	first := time.Date(today.Year(), today.Month(), today.Day(), 8, 0, 0, 0, surgut)
	if departureAt != nil {
		first = departureAt.In(surgut)
	}
	departures := make([]time.Time, 0, buses)
	for i := range buses {
		departures = append(departures, first.Add(virtualDuration(float64(i)*intervalSeconds)))
	}
	return departures
}

// TurnRestrictionsAvailable — в снимке OSM есть запреты поворотов.
func (p *Service) TurnRestrictionsAvailable() bool { return p.turnsAvailable }

func (p *Service) plan(number string, ids []string, departures []time.Time, useTraffic, roundTrip bool, closureRequests []plannermodel.Closure) ([]plannermodel.PlannedRoute, error) {
	number = strings.TrimSpace(number)
	if number == "" || len([]rune(number)) > 32 {
		return nil, domain.NewPlanRejectedError("укажите номер рейса длиной до 32 символов")
	}
	if len(ids) < 2 || len(ids) > MaxStops {
		return nil, domain.NewPlanRejectedError(fmt.Sprintf("выберите от 2 до %d остановок", MaxStops))
	}
	closures, err := p.roadClosures(closureRequests)
	if err != nil {
		return nil, err
	}
	stops := make([]plannerStop, len(ids))
	for i, id := range ids {
		stop, found := p.lookup[id]
		if !found {
			return nil, domain.NewPlanRejectedError(fmt.Sprintf("остановка №%d недоступна для проезда", i+1))
		}
		if i > 0 && id == ids[i-1] {
			return nil, domain.NewPlanRejectedError(fmt.Sprintf("остановки №%d и №%d совпадают", i, i+1))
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
	var legs []stopLeg
	if p.graph.HasTurnRestrictions() {
		legs, err = p.restrictedLegs(stops, turnaround)
	} else {
		legs, err = p.freeLegs(stops, turnaround)
	}
	if err != nil {
		return nil, err
	}
	if legsSeconds(legs) <= 0 {
		return nil, domain.NewPlanRejectedError("остановки расположены в одной точке дороги")
	}
	routes := make([]plannermodel.PlannedRoute, 0, len(departures))
	for _, departure := range departures {
		trip := p.newTrip(number, departure, stops, legs, turnaround, useTraffic && p.traffic.Active())
		routes = append(routes, p.applyClosures(trip, closuresAfter(closures, departure.Sub(departures[0]).Seconds())))
	}
	return routes, nil
}

func noPassageError(stops []plannerStop, turnaround, i int) error {
	if turnaround >= 0 && i > turnaround {
		return domain.NewPlanRejectedError(fmt.Sprintf("нет разрешённого проезда обратно от остановки «%s» до остановки «%s»", stops[i-1].Name, stops[i].Name))
	}
	return domain.NewPlanRejectedError(fmt.Sprintf("нет разрешённого проезда от остановки «%s» до остановки «%s»", stops[i-1].Name, stops[i].Name))
}

func (p *Service) freeLegs(stops []plannerStop, turnaround int) ([]stopLeg, error) {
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
			return nil, noPassageError(stops, turnaround, i)
		}
	}
	last := choices[len(choices)-1]
	best := 0
	for i, choice := range last {
		if choice.total < last[best].total {
			best = i
		}
	}
	legs := make([]stopLeg, len(stops))
	for i := len(stops) - 1; i >= 0; i-- {
		legs[i] = stopLeg{index: i, stop: stops[i], anchor: best, point: stops[i].anchors[best].point, parts: choices[i][best].leg.parts}
		best = choices[i][best].previous
	}
	return legs, nil
}

func (p *Service) restrictedLegs(stops []plannerStop, turnaround int) ([]stopLeg, error) {
	waypoints := make([][]roadnet.RoadWaypoint, len(stops))
	for i, stop := range stops {
		waypoints[i] = stop.waypoints()
	}
	parts, anchors, err := p.graph.FastestItinerary(waypoints, p.maxSpeedMS)
	if err != nil {
		var unreachable roadnet.UnreachableWaypointError
		if errors.As(err, &unreachable) && unreachable.Index > 0 && unreachable.Index < len(stops) {
			return nil, noPassageError(stops, turnaround, unreachable.Index)
		}
		return nil, err
	}
	legs := make([]stopLeg, len(stops))
	legs[0] = stopLeg{index: 0, stop: stops[0], anchor: anchors[0], point: stops[0].anchors[anchors[0]].point}
	for i, leg := range parts {
		stop := stops[i+1]
		legs[i+1] = stopLeg{index: i + 1, stop: stop, anchor: anchors[i+1], point: stop.anchors[anchors[i+1]].point, parts: p.routeParts(leg)}
	}
	return legs, nil
}

func (s plannerStop) waypoints() []roadnet.RoadWaypoint {
	waypoints := make([]roadnet.RoadWaypoint, 0, len(s.anchors))
	for _, anchor := range s.anchors {
		waypoints = append(waypoints, roadnet.RoadWaypoint{
			Node: anchor.enter, Step: anchor.step, Fraction: anchor.fraction, OnEdge: anchor.onEdge,
		})
	}
	return waypoints
}

func (p *Service) routeParts(parts []roadnet.RoadPart) []routePart {
	result := make([]routePart, 0, len(parts))
	for _, part := range parts {
		length := (part.To - part.From) * part.Step.Edge.Length
		seconds := length / min(part.Step.Edge.SpeedMS, p.maxSpeedMS)
		result = append(result, routePart{step: part.Step, from: part.From, to: part.To, length: length, seconds: seconds})
	}
	return result
}

func legsSeconds(legs []stopLeg) float64 {
	var total float64
	for _, leg := range legs {
		for _, part := range leg.parts {
			total += part.seconds
		}
	}
	return total
}
