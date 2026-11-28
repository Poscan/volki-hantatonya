package planner

import (
	"cmp"
	"math"
	"slices"
	"time"

	"surgut-transit/internal/helper"
	plannermodel "surgut-transit/internal/model/planner"

	"surgut-transit/internal/algo/trafficsignal"
	"surgut-transit/internal/service/traffic"
	"surgut-transit/pkg/geo"
)

type indexedStop struct {
	stop     plannermodel.Stop
	fraction float64
}

type routeEvent struct {
	point               geo.Point
	distance, driveTime float64
	stop                plannermodel.Stop
	required            bool
	turnaround          bool
	signal              bool
	offset              int
	profile             *traffic.Profile
}

func (p *Service) assemblePlan(number string, departure time.Time, stops []plannerStop, choices [][]plannerChoice, best, turnaround int, useTraffic bool) plannermodel.PlannedRoute {
	indices := make([]int, len(stops))
	for i := len(stops) - 1; i >= 0; i-- {
		indices[i] = best
		best = choices[i][best].previous
	}
	var distance, driveTime float64
	var events []routeEvent
	for i, stop := range stops {
		for _, part := range choices[i][indices[i]].leg.parts {
			events = append(events, p.partEvents(part, distance, driveTime, useTraffic)...)
			distance += part.length
			driveTime += part.seconds
		}
		events = append(events, routeEvent{
			point: stop.anchors[indices[i]].point, distance: distance, driveTime: driveTime,
			stop: stop.Stop, required: true, turnaround: i == turnaround,
		})
	}

	mergeNearbyStops(events)
	result := plannermodel.PlannedRoute{
		Number: number, DepartureAt: departure, DistanceM: distance, TrafficEnabled: useTraffic,
		SignalWaits: []plannermodel.SignalWait{},
	}
	var elapsed, previousDrive float64
	for i, event := range events {
		freeFlow := max(0, event.driveTime-previousDrive)
		movementTime := p.traffic.TravelSeconds(event.profile, departure.Add(virtualDuration(elapsed)), freeFlow)
		elapsed += movementTime
		result.TrafficDelaySeconds += max(0, movementTime-freeFlow)
		previousDrive = event.driveTime
		addPoint(&result, event, elapsed)
		if event.signal {
			wait := trafficsignal.WaitUntilGreen(departure.Add(virtualDuration(elapsed)), event.offset).Seconds()
			if wait > 0 {
				result.SignalWaits = append(result.SignalWaits, plannermodel.SignalWait{
					Position: event.point, FromSeconds: elapsed, ToSeconds: elapsed + wait,
				})
				elapsed += wait
				addPoint(&result, event, elapsed)
			}
		}
		if event.stop.ID != "" {
			result.Stops = append(result.Stops, plannermodel.Visit{
				Stop: event.stop, RoadPosition: event.point, Seconds: elapsed,
			})
			if event.turnaround {
				result.Turnaround = &plannermodel.Turnaround{
					StopIndex: len(result.Stops) - 1, PathIndex: len(result.Path) - 1, DistanceM: event.distance,
					ArrivalSeconds: elapsed, DepartureSeconds: elapsed + plannerDwell,
				}
			}
			if i > 0 && i < len(events)-1 {
				elapsed += plannerDwell
				addPoint(&result, event, elapsed)
			}
		}
	}
	result.DurationSeconds = elapsed
	return result
}

func virtualDuration(seconds float64) time.Duration {
	return time.Duration(math.Round(seconds * float64(time.Second)))
}

func (p *Service) partEvents(part routePart, distance, driveTime float64, useTraffic bool) []routeEvent {
	from, to := p.graph.Points[part.step.From], p.graph.Points[part.step.Edge.To]
	var profile *traffic.Profile
	if useTraffic {
		profile = p.traffic.Profile(p.graph.RoadEdge(part.step))
	}
	eventAt := func(fraction float64) routeEvent {
		ratio := (fraction - part.from) / (part.to - part.from)
		point := geo.Lerp(from, to, fraction)
		if fraction == 1 {
			point = to
		}
		return routeEvent{point: point, distance: distance + part.length*ratio, driveTime: driveTime + part.seconds*ratio, profile: profile}
	}
	var events []routeEvent
	for _, match := range p.edgeStops[part.step] {
		if match.fraction <= part.from || match.fraction > part.to {
			continue
		}
		event := eventAt(match.fraction)
		event.stop = match.stop
		events = append(events, event)
	}
	if part.to == 1 {
		for _, stop := range p.nodeStops[part.step.Edge.To] {
			event := eventAt(1)
			event.stop = stop
			events = append(events, event)
		}
		if offset, found := p.signals.ApproachOffset(from, to); found {
			const stopLineBeforeSignalM = 3
			fraction := max(part.from, 1-stopLineBeforeSignalM/part.step.Edge.Length)
			event := eventAt(fraction)
			event.signal, event.offset = true, offset
			events = append(events, event)
		}
	}
	slices.SortStableFunc(events, func(a, b routeEvent) int {
		if order := cmp.Compare(a.distance, b.distance); order != 0 {
			return order
		}
		if a.signal != b.signal {
			if a.signal {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.stop.ID, b.stop.ID)
	})
	return append(events, eventAt(part.to))
}

// Collapse adjacent OSM representations of the same stop on one pass.
func mergeNearbyStops(events []routeEvent) {
	previous := -1
	for i, event := range events {
		if event.stop.ID == "" {
			continue
		}
		if previous >= 0 {
			last := &events[previous]
			const samePlatformM = 35
			if event.distance-last.distance <= samePlatformM &&
				(event.stop.ID == last.stop.ID || slices.Equal(helper.NormalizeName(event.stop.Name), helper.NormalizeName(last.stop.Name))) &&
				!(event.required && last.required) {
				if event.required {
					last.stop = plannermodel.Stop{}
				} else {
					events[i].stop = plannermodel.Stop{}
					continue
				}
			}
		}
		previous = i
	}
}

func addPoint(plan *plannermodel.PlannedRoute, event routeEvent, seconds float64) {
	if n := len(plan.Path); n > 0 && seconds <= plan.Path[n-1].Seconds {
		return
	}
	plan.Path = append(plan.Path, plannermodel.RoutePoint{
		Point: event.point, Seconds: seconds, DistanceM: event.distance, TrafficDelaySeconds: plan.TrafficDelaySeconds,
	})
}
