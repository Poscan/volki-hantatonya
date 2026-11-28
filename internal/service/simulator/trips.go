package simulator

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"surgut-transit/internal/model"
	"surgut-transit/internal/service/assessment"
)

const completedTripsPerBus = 2

type TripSummary struct {
	ID          string     `json:"id"`
	VehicleID   string     `json:"vehicleId"`
	Plate       string     `json:"plate"`
	RouteID     string     `json:"routeId"`
	RouteNumber string     `json:"routeNumber"`
	ObservedAt  time.Time  `json:"observedAt"`
	StartedAt   time.Time  `json:"startedAt"`
	FinishedAt  *time.Time `json:"finishedAt,omitempty"`
	Partial     bool       `json:"partial"`
}

type GPSOutage struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
}

type Trip struct {
	TripSummary
	Route       *model.Route
	Checkpoints []assessment.Checkpoint
	Samples     []assessment.Sample
	Outages     []GPSOutage
	lap         int
	lostAt      time.Time
}

func (s *Simulator) Trips() []TripSummary {
	s.mu.Lock()
	defer s.mu.Unlock()
	result := make([]TripSummary, 0, len(s.buses))
	for _, bus := range s.buses {
		for i := len(bus.trips) - 1; i >= 0; i-- {
			result = append(result, bus.trips[i].TripSummary)
		}
	}
	slices.SortStableFunc(result, func(a, b TripSummary) int {
		if order := strings.Compare(a.RouteNumber, b.RouteNumber); order != 0 {
			return order
		}
		return strings.Compare(a.VehicleID, b.VehicleID)
	})
	return result
}

func (s *Simulator) Trip(id string) (Trip, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, bus := range s.buses {
		for _, trip := range bus.trips {
			if trip.ID == id {
				trip.Samples = slices.Clone(trip.Samples)
				trip.Outages = slices.Clone(trip.Outages)
				if !trip.lostAt.IsZero() {
					trip.Outages = append(trip.Outages, GPSOutage{trip.lostAt, trip.ObservedAt})
				}
				return trip, true
			}
		}
	}
	return Trip{}, false
}

func (s *Simulator) recordTrip(b *bus, observation model.Vehicle, at time.Time) {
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

func (trip *Trip) record(v model.Vehicle, at time.Time, force bool) {
	trip.ObservedAt = at
	if v.GPSUnavailable {
		if trip.lostAt.IsZero() {
			trip.lostAt = at
		}
		return
	}
	if !trip.lostAt.IsZero() {
		trip.Outages = append(trip.Outages, GPSOutage{trip.lostAt, at})
		trip.lostAt = time.Time{}
		force = true
	}
	if n := len(trip.Samples); n > 0 {
		last := trip.Samples[n-1].At
		if !at.After(last) || (!force && at.Sub(last) < assessment.SampleInterval) {
			return
		}
	}
	trip.Samples = append(trip.Samples, assessment.Sample{
		At: at, Position: v.Position, SpeedKMH: v.SpeedMS * 3.6, Bearing: v.Bearing,
	})
}

func (s *Simulator) newTrip(b *bus, start time.Time, distance float64) Trip {
	id := b.state.ID + "-" + strconv.FormatInt(start.UnixMilli(), 36) + "-" + strconv.Itoa(b.state.Laps+1)
	return Trip{
		TripSummary: TripSummary{
			ID: id, VehicleID: b.state.ID, Plate: b.state.Plate, RouteID: b.route.ID, RouteNumber: b.route.Number,
			StartedAt: start, Partial: distance > 0,
		},
		Route: b.route, Checkpoints: s.tripSchedule(b.route, start, distance), lap: b.state.Laps,
	}
}

// tripSchedule uses route speed limits and the configured mean dwell time.
func (s *Simulator) tripSchedule(route *model.Route, start time.Time, distance float64) []assessment.Checkpoint {
	checkpoints := make([]assessment.Checkpoint, 0, len(route.Stops))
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
		checkpoints = append(checkpoints, assessment.Checkpoint{Name: stop.Name, Position: position, Planned: planned})
		planned = planned.Add(dwell)
	}
	return checkpoints
}
