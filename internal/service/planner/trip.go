package planner

import (
	"time"

	plannermodel "surgut-transit/internal/model/planner"
	"surgut-transit/pkg/geo"
)

type stopVisit struct {
	seconds float64
	skipped bool
}

type tripPlan struct {
	route      plannermodel.PlannedRoute
	stops      []plannerStop
	parts      []routePart
	visits     []stopVisit
	turnaround int
}

type tripPosition struct {
	part         int
	fraction     float64
	seconds      float64
	distance     float64
	point        geo.Point
	trafficDelay float64
}

func (p *Service) newTrip(number string, departure time.Time, stops []plannerStop, legs []stopLeg, turnaround int, useTraffic bool) tripPlan {
	trip := tripPlan{
		route: plannermodel.PlannedRoute{
			Number: number, DepartureAt: departure, TrafficEnabled: useTraffic,
			SignalWaits: []plannermodel.SignalWait{}, Closures: []plannermodel.RoadClosure{},
			SkippedStops: []plannermodel.SkippedStop{}, Detours: []plannermodel.Detour{},
		},
		stops: stops, visits: make([]stopVisit, len(stops)), turnaround: turnaround,
	}
	arrivals := p.assembleLegs(&trip.route, legs, tripStart{}, turnaround)
	trip.addLegs(legs, arrivals)
	return trip
}

func (trip *tripPlan) addLegs(legs []stopLeg, arrivals []float64) {
	for i, leg := range legs {
		trip.parts = append(trip.parts, leg.parts...)
		trip.visits[leg.index] = stopVisit{seconds: arrivals[i]}
	}
}

func resumeSeconds(path []plannermodel.RoutePoint, moment float64) float64 {
	at := pointIndexAfter(path, moment)
	if at == 0 || at >= len(path) || path[at].DistanceM != path[at-1].DistanceM {
		return moment
	}
	for at+1 < len(path) && path[at+1].DistanceM == path[at].DistanceM {
		at++
	}
	return path[at].Seconds
}

func pointIndexAfter(path []plannermodel.RoutePoint, seconds float64) int {
	low, high := 0, len(path)
	for low < high {
		middle := (low + high) / 2
		if path[middle].Seconds <= seconds {
			low = middle + 1
		} else {
			high = middle
		}
	}
	return low
}

func pointAtSeconds(path []plannermodel.RoutePoint, seconds float64) plannermodel.RoutePoint {
	at := pointIndexAfter(path, seconds)
	if at == 0 {
		return path[0]
	}
	if at >= len(path) {
		return path[len(path)-1]
	}
	before, after := path[at-1], path[at]
	ratio := (seconds - before.Seconds) / (after.Seconds - before.Seconds)
	return plannermodel.RoutePoint{
		Point:               geo.Lerp(before.Point, after.Point, ratio),
		Seconds:             seconds,
		DistanceM:           before.DistanceM + ratio*(after.DistanceM-before.DistanceM),
		TrafficDelaySeconds: before.TrafficDelaySeconds + ratio*(after.TrafficDelaySeconds-before.TrafficDelaySeconds),
	}
}

func (trip tripPlan) positionAt(seconds float64) tripPosition {
	point := pointAtSeconds(trip.route.Path, seconds)
	position := tripPosition{seconds: seconds, distance: point.DistanceM, point: point.Point, trafficDelay: point.TrafficDelaySeconds}
	var start float64
	last := len(trip.parts) - 1
	for i, part := range trip.parts {
		end := start + part.length
		if point.DistanceM < end || i == last {
			fraction := part.from + (point.DistanceM-start)/part.step.Edge.Length
			position.part, position.fraction = i, min(max(fraction, part.from), part.to)
			return position
		}
		start = end
	}
	return position
}

func (trip tripPlan) remainingStops(seconds float64) []int {
	last := -1
	for i, visit := range trip.visits {
		if !visit.skipped && visit.seconds <= seconds {
			last = i
		}
	}
	remaining := make([]int, 0, len(trip.visits)-last-1)
	for i := last + 1; i < len(trip.visits); i++ {
		remaining = append(remaining, i)
	}
	return remaining
}

func (trip tripPlan) cutAt(position tripPosition) tripPlan {
	seconds := position.seconds
	route := trip.route
	route.Path = pathUntil(route.Path, position)
	route.Stops = visitsUntil(route.Stops, seconds)
	route.SignalWaits = signalWaitsUntil(route.SignalWaits, seconds)
	route.Detours = detoursUntil(route.Detours, seconds)
	if route.Turnaround != nil && route.Turnaround.ArrivalSeconds > seconds {
		route.Turnaround = nil
	}
	route.DistanceM, route.DurationSeconds, route.TrafficDelaySeconds = position.distance, seconds, position.trafficDelay

	parts := make([]routePart, 0, len(trip.parts))
	parts = append(parts, trip.parts[:position.part]...)
	if current := trip.parts[position.part]; position.fraction > current.from {
		ratio := (position.fraction - current.from) / (current.to - current.from)
		current.to, current.length, current.seconds = position.fraction, current.length*ratio, current.seconds*ratio
		parts = append(parts, current)
	}
	visits := make([]stopVisit, len(trip.visits))
	copy(visits, trip.visits)
	return tripPlan{route: route, stops: trip.stops, parts: parts, visits: visits, turnaround: trip.turnaround}
}

func pathUntil(path []plannermodel.RoutePoint, position tripPosition) []plannermodel.RoutePoint {
	kept := pointIndexAfter(path, position.seconds)
	result := make([]plannermodel.RoutePoint, kept, kept+1)
	copy(result, path[:kept])
	if kept == 0 || result[kept-1].Seconds < position.seconds {
		result = append(result, plannermodel.RoutePoint{
			Point: position.point, Seconds: position.seconds, DistanceM: position.distance, TrafficDelaySeconds: position.trafficDelay,
		})
	}
	return result
}

func visitsUntil(visits []plannermodel.Visit, seconds float64) []plannermodel.Visit {
	result := make([]plannermodel.Visit, 0, len(visits))
	for _, visit := range visits {
		if visit.Seconds <= seconds {
			result = append(result, visit)
		}
	}
	return result
}

func signalWaitsUntil(waits []plannermodel.SignalWait, seconds float64) []plannermodel.SignalWait {
	result := make([]plannermodel.SignalWait, 0, len(waits))
	for _, wait := range waits {
		if wait.FromSeconds < seconds {
			result = append(result, wait)
		}
	}
	return result
}

func detoursUntil(detours []plannermodel.Detour, seconds float64) []plannermodel.Detour {
	result := make([]plannermodel.Detour, 0, len(detours))
	for _, detour := range detours {
		if detour.FromSeconds < seconds {
			detour.ToSeconds = min(detour.ToSeconds, seconds)
			result = append(result, detour)
		}
	}
	return result
}

func (trip tripPlan) skippedStops() []plannermodel.SkippedStop {
	result := make([]plannermodel.SkippedStop, 0, len(trip.visits))
	for i, visit := range trip.visits {
		if visit.skipped {
			result = append(result, plannermodel.SkippedStop{Stop: trip.stops[i].Stop, Seconds: visit.seconds})
		}
	}
	return result
}
