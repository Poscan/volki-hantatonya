package simulator

import (
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"time"

	routemodel "surgut-transit/internal/model/route"
	tripmodel "surgut-transit/internal/model/trip"
	vehiclemodel "surgut-transit/internal/model/vehicle"
)

const completedTripsPerBus = 2

// tripState — рейс и служебное состояние записи: круг, на котором он идёт,
// и момент пропадания GPS.
type tripState struct {
	tripmodel.Trip
	lap      int
	lostAt   time.Time
	arrivals []stopArrival
}

func (s *Simulator) Trips() []tripmodel.Summary {
	s.mu.Lock()
	defer s.mu.Unlock()
	result := make([]tripmodel.Summary, 0, len(s.buses)*(completedTripsPerBus+1)+len(s.history))
	for _, bus := range s.buses {
		for i := len(bus.trips) - 1; i >= 0; i-- {
			result = append(result, bus.trips[i].Summary)
		}
	}
	for _, trip := range s.history {
		result = append(result, trip.Summary)
	}
	slices.SortStableFunc(result, func(a, b tripmodel.Summary) int {
		if order := strings.Compare(a.RouteNumber, b.RouteNumber); order != 0 {
			return order
		}
		return strings.Compare(a.VehicleID, b.VehicleID)
	})
	return result
}

func (s *Simulator) Trip(id string) (tripmodel.Trip, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, bus := range s.buses {
		for _, trip := range bus.trips {
			if trip.ID == id {
				trip.Samples = slices.Clone(trip.Samples)
				trip.Outages = slices.Clone(trip.Outages)
				if !trip.lostAt.IsZero() {
					trip.Outages = append(trip.Outages, tripmodel.GPSOutage{Start: trip.lostAt, End: trip.ObservedAt})
				}
				return trip.Trip, true
			}
		}
	}
	for _, trip := range s.history {
		if trip.ID == id {
			return trip, true
		}
	}
	return tripmodel.Trip{}, false
}

func (s *Simulator) recordTrip(b *bus, observation vehiclemodel.Vehicle, at time.Time) {
	if b.route.Length() <= 0 {
		return
	}
	if len(b.trips) == 0 {
		b.trips = append(b.trips, s.newTrip(b, at, b.state.Distance))
	}
	current := &b.trips[len(b.trips)-1]
	if b.state.Laps != current.lap {
		current.record(observation, at, true)
		current.FinishedAt = &at
		b.trips = append(b.trips, s.newTrip(b, at, 0))
		if len(b.trips) > completedTripsPerBus+1 {
			b.trips = slices.Delete(b.trips, 0, 1)
		}
		current = &b.trips[len(b.trips)-1]
	}
	current.record(observation, at, false)
}

func (trip *tripState) record(v vehiclemodel.Vehicle, at time.Time, force bool) {
	trip.ObservedAt = at
	if v.GPSUnavailable {
		if trip.lostAt.IsZero() {
			trip.lostAt = at
		}
		return
	}
	if !trip.lostAt.IsZero() {
		trip.Outages = append(trip.Outages, tripmodel.GPSOutage{Start: trip.lostAt, End: at})
		trip.lostAt = time.Time{}
		force = true
	}
	if n := len(trip.Samples); n > 0 {
		last := trip.Samples[n-1].At
		if !at.After(last) || (!force && at.Sub(last) < tripmodel.SampleInterval) {
			return
		}
	}
	trip.Samples = append(trip.Samples, tripmodel.Sample{
		At: at, Position: v.Position, SpeedKMH: v.SpeedMS * 3.6, Bearing: v.Bearing,
	})
}

func (s *Simulator) newTrip(b *bus, start time.Time, distance float64) tripState {
	id := b.state.ID + "-" + strconv.FormatInt(start.UnixMilli(), 36) + "-" + strconv.Itoa(b.state.Laps+1)
	arrivals := s.nominalArrivals(b.route, start, distance)
	return tripState{
		Trip: tripmodel.Trip{
			Summary: tripmodel.Summary{
				ID: id, VehicleID: b.state.ID, Plate: b.state.Plate, RouteID: b.route.ID, RouteNumber: b.route.Number,
				StartedAt: start, Partial: distance > 0,
			},
			Route: b.route, Checkpoints: checkpointsFor(b.route, arrivals),
		},
		lap:      b.state.Laps,
		arrivals: arrivals,
	}
}

const nominalTemper = 1

type stopArrival struct {
	stop int
	at   time.Time
}

func (s *Simulator) tripSchedule(route *routemodel.Route, start time.Time, distance float64) []tripmodel.Checkpoint {
	return checkpointsFor(route, s.nominalArrivals(route, start, distance))
}

func checkpointsFor(route *routemodel.Route, arrivals []stopArrival) []tripmodel.Checkpoint {
	checkpoints := make([]tripmodel.Checkpoint, 0, len(arrivals))
	for _, arrival := range arrivals {
		stop := route.Stops[arrival.stop]
		position, _ := route.Line.At(stop.Distance)
		checkpoints = append(checkpoints, tripmodel.Checkpoint{
			Name: stop.Name, Position: position, DistanceM: stop.Distance, Planned: arrival.at,
		})
	}
	return checkpoints
}

func (s *Simulator) nominalArrivals(route *routemodel.Route, start time.Time, distance float64) []stopArrival {
	expected := stopsFrom(route, distance)
	if expected == 0 {
		return nil
	}
	engine := s.nominalEngine()
	b := &bus{
		route:  route,
		temper: nominalTemper,
		state: vehiclemodel.Vehicle{
			Distance: distance, Status: vehiclemodel.VehicleMoving, NextStop: nextStopIndex(route, distance),
		},
	}
	arrivals := make([]stopArrival, 0, expected)
	for at := start; len(arrivals) < expected && b.state.Laps == 0 && at.Sub(start) < maxTripDuration; {
		at = at.Add(time.Second)
		engine.advance(b, 1, at)
		if isNewArrival(b, arrivals) {
			arrivals = append(arrivals, stopArrival{stop: b.state.NextStop, at: at})
		}
	}
	return arrivals
}

func (s *Simulator) nominalEngine() *Simulator {
	cfg := s.cfg
	cfg.DwellMin = s.meanDwell()
	cfg.DwellMax = cfg.DwellMin
	return &Simulator{cfg: cfg, rnd: rand.New(rand.NewPCG(0, 0))}
}

func (s *Simulator) meanDwell() time.Duration {
	return s.cfg.DwellMin + (s.cfg.DwellMax-s.cfg.DwellMin)/2
}

func (b *bus) scheduledDeparture(ready time.Time, dwell time.Duration) time.Time {
	if len(b.trips) == 0 {
		return ready
	}
	for _, arrival := range b.trips[len(b.trips)-1].arrivals {
		if arrival.stop == b.state.NextStop {
			return later(ready, arrival.at.Add(dwell))
		}
	}
	return ready
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func stopsFrom(route *routemodel.Route, distance float64) int {
	count := 0
	for _, stop := range route.Stops {
		if stop.Distance >= distance {
			count++
		}
	}
	return count
}

func isNewArrival(b *bus, arrivals []stopArrival) bool {
	if b.state.Status != vehiclemodel.VehicleAtStop {
		return false
	}
	return len(arrivals) == 0 || arrivals[len(arrivals)-1].stop != b.state.NextStop
}
