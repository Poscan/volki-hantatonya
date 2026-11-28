package planner

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"slices"

	"surgut-transit/internal/algo/roadnet"
	"surgut-transit/internal/error/planner/domain"
	plannermodel "surgut-transit/internal/model/planner"
)

const (
	MaxClosures          = 10
	maxClosureOffsetM    = 60
	maxStopDetourSeconds = 300
)

type roadClosure struct {
	request plannermodel.Closure
	road    roadnet.RoadPosition
	steps   []roadnet.Step
}

func (p *Service) roadClosures(requests []plannermodel.Closure) ([]roadClosure, error) {
	if len(requests) > MaxClosures {
		return nil, domain.NewPlanRejectedError(fmt.Sprintf("можно поставить не больше %d перекрытий", MaxClosures))
	}
	closures := make([]roadClosure, 0, len(requests))
	for i, request := range requests {
		if err := validClosureTime(request, i); err != nil {
			return nil, err
		}
		road, offset := p.graph.NearestRoad(request.Position)
		if offset > maxClosureOffsetM {
			return nil, domain.NewPlanRejectedError(fmt.Sprintf("перекрытие №%d дальше %d м от дороги", i+1, maxClosureOffsetM))
		}
		closures = append(closures, roadClosure{request: request, road: road, steps: p.graph.BothDirections(road.Step)})
	}
	return closures, nil
}

func validClosureTime(request plannermodel.Closure, i int) error {
	from := request.FromSeconds
	if math.IsNaN(from) || math.IsInf(from, 0) || from < 0 {
		return domain.NewPlanRejectedError(fmt.Sprintf("у перекрытия №%d неверное время начала", i+1))
	}
	if to := request.ToSeconds; to != nil && (math.IsNaN(*to) || math.IsInf(*to, 0) || *to < from) {
		return domain.NewPlanRejectedError(fmt.Sprintf("перекрытие №%d снято раньше, чем поставлено", i+1))
	}
	return nil
}

func closuresAfter(closures []roadClosure, shiftSeconds float64) []roadClosure {
	if shiftSeconds == 0 {
		return closures
	}
	shifted := make([]roadClosure, 0, len(closures))
	for _, closure := range closures {
		to := closure.request.ToSeconds
		if to != nil && *to <= shiftSeconds {
			continue
		}
		closure.request.FromSeconds = max(0, closure.request.FromSeconds-shiftSeconds)
		if to != nil {
			moved := *to - shiftSeconds
			closure.request.ToSeconds = &moved
		}
		shifted = append(shifted, closure)
	}
	return shifted
}

func (p *Service) applyClosures(trip tripPlan, closures []roadClosure) plannermodel.PlannedRoute {
	applied := roadnet.ClosedRoads{}
	for _, moment := range closureMoments(closures) {
		closed := closedRoadsAt(closures, moment)
		if !p.closuresMatter(trip, moment, applied, closed) {
			continue
		}
		trip = p.replanFrom(trip, moment, closed)
		applied = closed
	}
	for _, closure := range closures {
		trip.route.Closures = append(trip.route.Closures, plannermodel.RoadClosure{
			Closure: closure.request, RoadPosition: closure.road.Point, RoadName: p.graph.RoadEdge(closure.road.Step).Name,
		})
	}
	trip.route.SkippedStops = trip.skippedStops()
	return trip.route
}

func (p *Service) closuresMatter(trip tripPlan, moment float64, applied, closed roadnet.ClosedRoads) bool {
	for step := range applied {
		if !closed[step] {
			return true
		}
	}
	resume := resumeSeconds(trip.route.Path, moment)
	if resume >= trip.route.DurationSeconds {
		return false
	}
	return usesClosedRoad(p.partsAfter(trip, trip.positionAt(resume)), closed)
}

func closureMoments(closures []roadClosure) []float64 {
	moments := make([]float64, 0, 2*len(closures))
	for _, closure := range closures {
		moments = append(moments, closure.request.FromSeconds)
		if closure.request.ToSeconds != nil {
			moments = append(moments, *closure.request.ToSeconds)
		}
	}
	slices.Sort(moments)
	return slices.Compact(moments)
}

func closedRoadsAt(closures []roadClosure, moment float64) roadnet.ClosedRoads {
	closed := roadnet.ClosedRoads{}
	for _, closure := range closures {
		to := closure.request.ToSeconds
		if closure.request.FromSeconds <= moment && (to == nil || moment < *to) {
			closed.Add(closure.steps)
		}
	}
	return closed
}

func usesClosedRoad(parts []routePart, closed roadnet.ClosedRoads) bool {
	for _, part := range parts {
		if closed[part.step] {
			return true
		}
	}
	return false
}

func (p *Service) replanFrom(trip tripPlan, moment float64, closed roadnet.ClosedRoads) tripPlan {
	resume := resumeSeconds(trip.route.Path, moment)
	if resume >= trip.route.DurationSeconds {
		return trip
	}
	position := trip.positionAt(resume)
	remaining := trip.remainingStops(resume)
	if len(remaining) == 0 {
		return trip
	}
	start := positionWaypoint(trip, position)
	targets := freeTargets(trip.stops, remaining)
	baseline, err := p.searchLegs(start, targets, nil)
	legs, skipped := baseline, []int(nil)
	if err != nil {
		legs, skipped = p.reachableLegs(start, targets, closed)
	} else if len(closed) > 0 {
		legs, skipped = p.detourLegs(trip, start, baseline, closed)
	}
	if len(skipped) == 0 && slices.Equal(legsParts(legs), p.partsAfter(trip, position)) {
		return trip
	}
	next := trip.cutAt(position)
	for _, index := range skipped {
		next.visits[index] = stopVisit{seconds: resume, skipped: true}
	}
	tail := tripStart{seconds: resume, distance: position.distance, resumed: true}
	next.addLegs(legs, p.assembleLegs(&next.route, legs, tail, next.turnaround))
	if len(closed) > 0 && err == nil {
		next.route.Detours = append(next.route.Detours, p.detoursAgainst(next, legs, baseline, tail)...)
	}
	return next
}

type legTarget struct {
	stop      plannerStop
	index     int
	waypoints []roadnet.RoadWaypoint
	anchors   []int
}

func freeTarget(stop plannerStop, index int) legTarget {
	anchors := make([]int, len(stop.anchors))
	for i := range anchors {
		anchors[i] = i
	}
	return legTarget{stop: stop, index: index, waypoints: stop.waypoints(), anchors: anchors}
}

func freeTargets(stops []plannerStop, indices []int) []legTarget {
	targets := make([]legTarget, 0, len(indices))
	for _, index := range indices {
		targets = append(targets, freeTarget(stops[index], index))
	}
	return targets
}

func legTargets(legs []stopLeg) []legTarget {
	targets := make([]legTarget, 0, len(legs))
	for _, leg := range legs {
		targets = append(targets, freeTarget(leg.stop, leg.index))
	}
	return targets
}

func fixedTarget(leg stopLeg) legTarget {
	return legTarget{
		stop: leg.stop, index: leg.index,
		waypoints: []roadnet.RoadWaypoint{leg.stop.waypoints()[leg.anchor]}, anchors: []int{leg.anchor},
	}
}

func positionWaypoint(trip tripPlan, position tripPosition) []roadnet.RoadWaypoint {
	part := trip.parts[position.part]
	return []roadnet.RoadWaypoint{{Step: part.step, Fraction: position.fraction, OnEdge: true}}
}

func (p *Service) searchLegs(start []roadnet.RoadWaypoint, targets []legTarget, closed roadnet.ClosedRoads) ([]stopLeg, error) {
	waypoints := make([][]roadnet.RoadWaypoint, 0, len(targets)+1)
	waypoints = append(waypoints, start)
	for _, target := range targets {
		waypoints = append(waypoints, target.waypoints)
	}
	parts, choices, err := p.graph.FastestItineraryAvoiding(waypoints, p.maxSpeedMS, closed)
	if err != nil {
		return nil, err
	}
	legs := make([]stopLeg, len(targets))
	for i, target := range targets {
		anchor := target.anchors[choices[i+1]]
		legs[i] = stopLeg{
			index: target.index, stop: target.stop, anchor: anchor,
			point: target.stop.anchors[anchor].point, parts: p.routeParts(parts[i]),
		}
	}
	return legs, nil
}

func (p *Service) reachableLegs(start []roadnet.RoadWaypoint, targets []legTarget, closed roadnet.ClosedRoads) ([]stopLeg, []int) {
	var skipped []int
	for len(targets) > 0 {
		legs, err := p.searchLegs(start, targets, closed)
		if err == nil {
			return legs, skipped
		}
		at, found := unreachableTarget(err, len(targets))
		if !found {
			break
		}
		skipped = append(skipped, targets[at].index)
		targets = withoutTarget(targets, at)
	}
	for _, target := range targets {
		skipped = append(skipped, target.index)
	}
	return nil, skipped
}

func unreachableTarget(err error, targets int) (int, bool) {
	var unreachable roadnet.UnreachableWaypointError
	if !errors.As(err, &unreachable) || unreachable.Index < 1 || unreachable.Index > targets {
		return 0, false
	}
	return unreachable.Index - 1, true
}

func withoutTarget(targets []legTarget, at int) []legTarget {
	result := make([]legTarget, 0, len(targets)-1)
	result = append(result, targets[:at]...)
	return append(result, targets[at+1:]...)
}

type detourWindow struct {
	first, last int
	fixedEnd    bool
}

func closedWindows(baseline []stopLeg, closed roadnet.ClosedRoads) []detourWindow {
	var windows []detourWindow
	for i, leg := range baseline {
		if !usesClosedRoad(leg.parts, closed) {
			continue
		}
		window := detourWindow{first: i, last: min(i+1, len(baseline)-1), fixedEnd: i+1 < len(baseline)}
		if n := len(windows); n > 0 && i <= windows[n-1].last {
			windows[n-1].last, windows[n-1].fixedEnd = window.last, window.fixedEnd
			continue
		}
		windows = append(windows, window)
	}
	return windows
}

func (p *Service) detourLegs(trip tripPlan, start []roadnet.RoadWaypoint, baseline []stopLeg, closed roadnet.ClosedRoads) ([]stopLeg, []int) {
	legs := make([]stopLeg, 0, len(baseline))
	var skipped []int
	next := 0
	for _, window := range closedWindows(baseline, closed) {
		legs = append(legs, baseline[next:window.first]...)
		windowStart := start
		if window.first > 0 {
			windowStart = fixedTarget(baseline[window.first-1]).waypoints
		}
		replaced, windowSkipped, found := p.windowLegs(trip, windowStart, baseline[window.first:window.last+1], window.fixedEnd, closed)
		if !found {
			replaced, windowSkipped = p.reachableLegs(windowStart, legTargets(baseline[window.first:]), closed)
			legs = append(legs, replaced...)
			skipped = append(skipped, windowSkipped...)
			next = len(baseline)
			break
		}
		legs = append(legs, replaced...)
		skipped = append(skipped, windowSkipped...)
		next = window.last + 1
	}
	legs = append(legs, baseline[next:]...)
	slices.Sort(skipped)
	return legs, skipped
}

func (p *Service) windowLegs(trip tripPlan, start []roadnet.RoadWaypoint, usual []stopLeg, fixedEnd bool, closed roadnet.ClosedRoads) ([]stopLeg, []int, bool) {
	free := usual
	var end []legTarget
	if fixedEnd {
		free = usual[:len(usual)-1]
		end = []legTarget{fixedTarget(usual[len(usual)-1])}
	}
	search := func(targets []legTarget, closed roadnet.ClosedRoads) ([]stopLeg, error) {
		all := make([]legTarget, 0, len(targets)+len(end))
		all = append(all, targets...)
		return p.searchLegs(start, append(all, end...), closed)
	}

	targets := legTargets(free)
	var skipped []int
	var legs []stopLeg
	for {
		found, err := search(targets, closed)
		if err == nil {
			legs = found
			break
		}
		at, unreachable := unreachableTarget(err, len(targets))
		if !unreachable {
			return nil, nil, false
		}
		skipped = append(skipped, targets[at].index)
		targets = withoutTarget(targets, at)
	}

	lastStop := len(trip.stops) - 1
	for _, candidate := range free {
		at := slices.IndexFunc(targets, func(target legTarget) bool { return target.index == candidate.index })
		if at < 0 || candidate.index == trip.turnaround || candidate.index == lastStop {
			continue
		}
		without := withoutTarget(targets, at)
		shorter, err := search(without, closed)
		if err != nil {
			continue
		}
		if p.extraServingSeconds(search, targets, without, legs, shorter) > maxStopDetourSeconds {
			targets, legs = without, shorter
			skipped = append(skipped, candidate.index)
		}
	}
	return legs, skipped, true
}

func (p *Service) extraServingSeconds(search func([]legTarget, roadnet.ClosedRoads) ([]stopLeg, error), with, without []legTarget, legs, shorter []stopLeg) float64 {
	usual, err := search(with, nil)
	if err != nil {
		return 0
	}
	usualShorter, err := search(without, nil)
	if err != nil {
		return 0
	}
	closedServing := legsSeconds(legs) - legsSeconds(shorter)
	usualServing := legsSeconds(usual) - legsSeconds(usualShorter)
	return closedServing - usualServing
}

func (p *Service) partsAfter(trip tripPlan, position tripPosition) []routePart {
	parts := make([]routePart, 0, len(trip.parts)-position.part)
	current := trip.parts[position.part]
	if position.fraction < current.to {
		parts = append(parts, p.routeParts([]roadnet.RoadPart{{Step: current.step, From: position.fraction, To: current.to}})...)
	}
	return append(parts, trip.parts[position.part+1:]...)
}

func legsParts(legs []stopLeg) []routePart {
	count := 0
	for _, leg := range legs {
		count += len(leg.parts)
	}
	parts := make([]routePart, 0, count)
	for _, leg := range legs {
		parts = append(parts, leg.parts...)
	}
	return parts
}

type routeSection struct {
	detour, usual           []routePart
	detourStart, usualStart float64
}

func (p *Service) detoursAgainst(next tripPlan, legs, baseline []stopLeg, start tripStart) []plannermodel.Detour {
	sections := changedSections(legs, baseline)
	if len(sections) == 0 {
		return nil
	}
	usual := plannermodel.PlannedRoute{
		DepartureAt: next.route.DepartureAt, TrafficEnabled: next.route.TrafficEnabled,
		TrafficDelaySeconds: pointAtSeconds(next.route.Path, start.seconds).TrafficDelaySeconds,
	}
	p.assembleLegs(&usual, baseline, start, next.turnaround)
	detours := make([]plannermodel.Detour, 0, len(sections))
	for _, section := range sections {
		detours = append(detours, section.plannedDetour(next.route.Path, usual.Path, start.distance))
	}
	return detours
}

func changedSections(legs, baseline []stopLeg) []routeSection {
	var sections []routeSection
	var detourDistance, usualDistance float64
	opened := false
	next := 0
	for _, leg := range legs {
		var usual []routePart
		for next < len(baseline) && baseline[next].index <= leg.index {
			usual = append(usual, baseline[next].parts...)
			next++
		}
		if slices.Equal(leg.parts, usual) {
			opened = false
		} else {
			if !opened {
				sections = append(sections, routeSection{detourStart: detourDistance, usualStart: usualDistance})
				opened = true
			}
			last := &sections[len(sections)-1]
			last.detour = append(last.detour, leg.parts...)
			last.usual = append(last.usual, usual...)
		}
		detourDistance += partsLength(leg.parts)
		usualDistance += partsLength(usual)
	}
	if next < len(baseline) {
		if !opened {
			sections = append(sections, routeSection{detourStart: detourDistance, usualStart: usualDistance})
		}
		last := &sections[len(sections)-1]
		for ; next < len(baseline); next++ {
			last.usual = append(last.usual, baseline[next].parts...)
		}
	}
	return sections
}

func (s routeSection) plannedDetour(detourPath, usualPath []plannermodel.RoutePoint, startDistance float64) plannermodel.Detour {
	common := commonPrefix(s.detour, s.usual)
	same := commonSuffix(s.detour[common:], s.usual[common:])
	sharedStart := partsLength(s.detour[:common])
	detourFrom := startDistance + s.detourStart + sharedStart
	detourTo := detourFrom + partsLength(s.detour[common:len(s.detour)-same])
	usualFrom := startDistance + s.usualStart + sharedStart
	usualTo := usualFrom + partsLength(s.usual[common:len(s.usual)-same])

	fromSeconds := secondsAtDistance(detourPath, detourFrom)
	toSeconds := secondsAtDistance(detourPath, detourTo)
	usualSeconds := secondsAtDistance(usualPath, usualTo) - secondsAtDistance(usualPath, usualFrom)
	return plannermodel.Detour{
		FromSeconds: fromSeconds, ToSeconds: toSeconds,
		ExtraDistanceM: (detourTo - detourFrom) - (usualTo - usualFrom),
		ExtraSeconds:   (toSeconds - fromSeconds) - usualSeconds,
	}
}

func commonPrefix(a, b []routePart) int {
	n := 0
	for n < len(a) && n < len(b) && a[n] == b[n] {
		n++
	}
	return n
}

func commonSuffix(a, b []routePart) int {
	n := 0
	for n < len(a) && n < len(b) && a[len(a)-1-n] == b[len(b)-1-n] {
		n++
	}
	return n
}

func partsLength(parts []routePart) float64 {
	var length float64
	for _, part := range parts {
		length += part.length
	}
	return length
}

func secondsAtDistance(path []plannermodel.RoutePoint, distance float64) float64 {
	at, _ := slices.BinarySearchFunc(path, distance, func(point plannermodel.RoutePoint, target float64) int {
		return cmp.Compare(point.DistanceM, target)
	})
	if at >= len(path) {
		return path[len(path)-1].Seconds
	}
	if at == 0 {
		return path[0].Seconds
	}
	before, after := path[at-1], path[at]
	ratio := (distance - before.DistanceM) / (after.DistanceM - before.DistanceM)
	return before.Seconds + ratio*(after.Seconds-before.Seconds)
}
