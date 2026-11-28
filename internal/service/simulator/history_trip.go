package simulator

import (
	"math"
	"math/rand/v2"
	"slices"
	"time"

	"surgut-transit/internal/algo/assessment"
	routemodel "surgut-transit/internal/model/route"
	tripmodel "surgut-transit/internal/model/trip"
	vehiclemodel "surgut-transit/internal/model/vehicle"
	"surgut-transit/pkg/geo"
)

const (
	metersPerDegree    = 111195.08
	gpsJitterSigmaM    = 6
	gpsSpikes          = 5
	gpsSpikeMinM       = 150
	gpsSpikeMaxM       = 350
	gpsSpikeSpacing    = 4
	gpsSpikeMinKMH     = 10
	shortLossMin       = 40 * time.Second
	shortLossMax       = 90 * time.Second
	longLossMin        = 3 * time.Minute
	longLossMax        = 6 * time.Minute
	shortLossEarliest  = 0.15
	shortLossLatest    = 0.4
	longLossEarliest   = 0.55
	longLossLatest     = 0.8
	initialTemper      = 0.85
	temperRange        = 0.25
	minHistoryDuration = 10 * time.Minute
)

type historyRecorder struct {
	engine   *Simulator
	route    *routemodel.Route
	bus      *bus
	trip     tripState
	problems []string
	random   *rand.Rand
	detour   *detourRoute
	losses   []gpsLoss
	driven   []float64
}

func (s *Simulator) newHistoryRecorder(route *routemodel.Route, vehicle vehiclemodel.Vehicle, start time.Time, problems []string, random *rand.Rand) *historyRecorder {
	b := &bus{
		route:  route,
		temper: initialTemper + random.Float64()*temperRange,
		state: vehiclemodel.Vehicle{
			ID: vehicle.ID, RouteID: route.ID, Plate: vehicle.Plate,
			Status: vehiclemodel.VehicleMoving, NextStop: nextStopIndex(route, 0),
		},
	}
	trip := tripState{Trip: tripmodel.Trip{
		Summary: tripmodel.Summary{
			ID: historyTripID(vehicle.ID, start), VehicleID: vehicle.ID, Plate: vehicle.Plate,
			RouteID: route.ID, RouteNumber: route.Number, StartedAt: start, Problems: problems,
		},
		Route: route, Checkpoints: s.tripSchedule(route, start, 0),
	}}
	return &historyRecorder{
		engine: &Simulator{cfg: s.cfg, rnd: random}, route: route, bus: b, trip: trip,
		problems: problems, random: random,
	}
}

func (r *historyRecorder) useDetour(detour detourRoute) {
	r.detour = &detour
	r.bus.route = detour.route
}

func (r *historyRecorder) drive() tripmodel.Trip {
	start := r.trip.StartedAt
	if slices.Contains(r.problems, tripmodel.ProblemGPSLoss) {
		r.losses = gpsLossWindows(start, r.plannedDuration(), r.random)
	}
	at := r.driveLap(start)
	r.trip.FinishedAt = &at
	if !r.trip.lostAt.IsZero() {
		r.trip.Outages = append(r.trip.Outages, tripmodel.GPSOutage{Start: r.trip.lostAt, End: at})
	}
	r.trip.ObservedAt = at
	r.trip.PlannedEvents = r.plannedEvents()
	return r.trip.Trip
}

func (r *historyRecorder) driveLap(start time.Time) time.Time {
	r.engine.place(r.bus, start)
	r.trip.record(r.bus.gpsObservation(start), start, false)
	r.driven = append(r.driven, 0)
	at := start
	for r.bus.state.Laps == 0 && at.Sub(start) < maxTripDuration {
		at = at.Add(time.Second)
		r.engine.advance(r.bus, 1, at)
		r.bus.gpsLoss = r.lossAt(at)
		finished := r.bus.state.Laps > 0
		distance := r.bus.state.Distance
		if finished {
			distance = r.bus.route.Length()
		}
		r.driven = append(r.driven, distance)
		r.trip.record(r.bus.gpsObservation(at), at, finished)
	}
	return at
}

func (r *historyRecorder) plannedDuration() time.Duration {
	checkpoints := r.trip.Checkpoints
	if len(checkpoints) == 0 {
		return minHistoryDuration
	}
	return max(minHistoryDuration, checkpoints[len(checkpoints)-1].Planned.Sub(r.trip.StartedAt))
}

func gpsLossWindows(start time.Time, duration time.Duration, random *rand.Rand) []gpsLoss {
	short := gpsLossWindow(start, duration, shortLossEarliest, shortLossLatest, shortLossMin, shortLossMax, random)
	long := gpsLossWindow(start, duration, longLossEarliest, longLossLatest, longLossMin, longLossMax, random)
	return []gpsLoss{short, long}
}

func gpsLossWindow(start time.Time, duration time.Duration, earliest, latest float64, shortest, longest time.Duration, random *rand.Rand) gpsLoss {
	part := earliest + random.Float64()*(latest-earliest)
	from := start.Add(time.Duration(part * float64(duration))).Truncate(time.Second)
	length := shortest + time.Duration(random.Int64N(int64(longest-shortest)+1))
	return gpsLoss{start: from, end: from.Add(length.Truncate(time.Second))}
}

func (r *historyRecorder) lossAt(at time.Time) gpsLoss {
	for _, loss := range r.losses {
		if at.Before(loss.end) {
			return loss
		}
	}
	return gpsLoss{}
}

func (r *historyRecorder) plannedEvents() []tripmodel.PlannedEvent {
	events := make([]tripmodel.PlannedEvent, 0, len(r.trip.Outages)+gpsSpikes+2)
	for _, outage := range r.trip.Outages {
		events = append(events, tripmodel.PlannedEvent{
			Kind: tripmodel.ProblemGPSLoss, From: outage.Start, To: outage.End,
			FromDistanceM: r.plannedDistanceAt(outage.Start), ToDistanceM: r.plannedDistanceAt(outage.End),
		})
	}
	if r.detour != nil {
		events = append(events, r.detourEvent())
	}
	if slices.Contains(r.problems, tripmodel.ProblemGPSNoise) {
		events = append(events, r.addJitter())
		events = append(events, r.addSpikes()...)
	}
	slices.SortStableFunc(events, func(a, b tripmodel.PlannedEvent) int { return a.From.Compare(b.From) })
	return events
}

func (r *historyRecorder) secondsAt(at time.Time) int {
	return min(len(r.driven)-1, max(0, int(at.Sub(r.trip.StartedAt)/time.Second)))
}

func (r *historyRecorder) plannedDistanceAt(at time.Time) float64 {
	driven := r.driven[r.secondsAt(at)]
	if r.detour == nil {
		return driven
	}
	return r.detour.plannedDistance(driven)
}

func (r *historyRecorder) timeAtDriven(distance float64) time.Time {
	for second, driven := range r.driven {
		if driven >= distance {
			return r.trip.StartedAt.Add(time.Duration(second) * time.Second)
		}
	}
	return r.trip.ObservedAt
}

func (r *historyRecorder) detourEvent() tripmodel.PlannedEvent {
	detour := r.detour
	return tripmodel.PlannedEvent{
		Kind:          tripmodel.ProblemRoadDetour,
		From:          r.timeAtDriven(detour.fromDistanceM),
		To:            r.timeAtDriven(detour.fromDistanceM + detour.lengthM),
		FromDistanceM: detour.fromDistanceM, ToDistanceM: detour.toDistanceM,
		Street: detour.street, MaxDistanceM: detour.maxDistanceM, SkippedStops: detour.skippedStops,
	}
}

func (r *historyRecorder) addJitter() tripmodel.PlannedEvent {
	samples := r.trip.Samples
	largest := 0.0
	for i := range samples {
		east, north := r.random.NormFloat64()*gpsJitterSigmaM, r.random.NormFloat64()*gpsJitterSigmaM
		samples[i].Position = shifted(samples[i].Position, east, north)
		largest = max(largest, math.Hypot(east, north))
	}
	return tripmodel.PlannedEvent{
		Kind: tripmodel.ProblemGPSNoise, From: r.trip.StartedAt, To: r.trip.ObservedAt,
		FromDistanceM: 0, ToDistanceM: r.route.Length(), MaxDistanceM: largest,
	}
}

func (r *historyRecorder) addSpikes() []tripmodel.PlannedEvent {
	samples := r.trip.Samples
	events := make([]tripmodel.PlannedEvent, 0, gpsSpikes)
	for _, i := range r.spikeIndices() {
		sample := &samples[i]
		offset := gpsSpikeMinM + r.random.Float64()*(gpsSpikeMaxM-gpsSpikeMinM)
		if r.random.IntN(2) == 0 {
			offset = -offset
		}
		course := sample.Bearing * math.Pi / 180
		sample.Position = shifted(sample.Position, math.Cos(course)*offset, -math.Sin(course)*offset)
		distance := r.plannedDistanceAt(sample.At)
		events = append(events, tripmodel.PlannedEvent{
			Kind: tripmodel.EventGPSSpike, From: sample.At, To: sample.At,
			FromDistanceM: distance, ToDistanceM: distance,
			MaxDistanceM: assessment.DistanceToRoute(r.route.Line.Points, sample.Position),
		})
	}
	return events
}

func (r *historyRecorder) spikeIndices() []int {
	samples := r.trip.Samples
	chosen := make([]int, 0, gpsSpikes)
	for _, i := range r.random.Perm(len(samples)) {
		if len(chosen) == gpsSpikes {
			break
		}
		if isSpikeCandidate(samples, i) && farFromChosen(chosen, i) {
			chosen = append(chosen, i)
		}
	}
	slices.Sort(chosen)
	return chosen
}

func isSpikeCandidate(samples []tripmodel.Sample, i int) bool {
	if i < 2 || i > len(samples)-3 || samples[i].SpeedKMH < gpsSpikeMinKMH {
		return false
	}
	return samples[i+1].At.Sub(samples[i-1].At) <= 2*tripmodel.SampleInterval
}

func farFromChosen(chosen []int, i int) bool {
	for _, other := range chosen {
		if max(other-i, i-other) < gpsSpikeSpacing {
			return false
		}
	}
	return true
}

func shifted(point geo.Point, eastM, northM float64) geo.Point {
	return geo.Point{
		Lat: point.Lat + northM/metersPerDegree,
		Lon: point.Lon + eastM/(metersPerDegree*math.Cos(point.Lat*math.Pi/180)),
	}
}
