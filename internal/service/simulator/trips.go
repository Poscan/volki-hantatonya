package simulator

import (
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
	lap    int
	lostAt time.Time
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
	return tripState{
		Trip: tripmodel.Trip{
			Summary: tripmodel.Summary{
				ID: id, VehicleID: b.state.ID, Plate: b.state.Plate, RouteID: b.route.ID, RouteNumber: b.route.Number,
				StartedAt: start, Partial: distance > 0,
			},
			Route: b.route, Checkpoints: s.tripSchedule(b.route, start, distance),
		},
		lap: b.state.Laps,
	}
}

// tripSchedule uses route speed limits and the configured mean dwell time.
func (s *Simulator) tripSchedule(route *routemodel.Route, start time.Time, distance float64) []tripmodel.Checkpoint {
	checkpoints := make([]tripmodel.Checkpoint, 0, len(route.Stops))
	segment := route.Line.Segment(distance)
	dwell := s.cfg.DwellMin + (s.cfg.DwellMax-s.cfg.DwellMin)/2
	planned := start
	for _, stop := range route.Stops {
		if stop.Distance < distance {
			continue
		}
		for distance < stop.Distance && segment < len(route.SegmentSpeedMS) {
			end := min(stop.Distance, route.Line.Cum[segment+1])
			speed := max(1, min(s.cfg.MaxSpeedKMH/3.6, route.SegmentSpeedMS[segment]))
			planned = planned.Add(time.Duration((end - distance) / speed * float64(time.Second)))
			distance = end
			if end >= route.Line.Cum[segment+1] {
				segment++
			}
		}
		position, _ := route.Line.At(stop.Distance)
		checkpoints = append(checkpoints, tripmodel.Checkpoint{Name: stop.Name, Position: position, Planned: planned})
		planned = planned.Add(dwell)
	}
	return checkpoints
}
