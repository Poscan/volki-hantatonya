package simulator

import (
	"cmp"
	"hash/fnv"
	"math/rand/v2"
	"slices"
	"strconv"
	"time"

	"surgut-transit/internal/algo/roadnet"
	routemodel "surgut-transit/internal/model/route"
	tripmodel "surgut-transit/internal/model/trip"
	vehiclemodel "surgut-transit/internal/model/vehicle"
)

const (
	maxTripDuration            = 4 * time.Hour
	day                        = 24 * time.Hour
	historyFailureRouteNumber  = "112"
	historyFailureOutageMargin = 2 * time.Minute
	historyFailureSpeedKMH     = 30
)

var (
	surgutTime        = time.FixedZone("Сургут", 5*60*60)
	historyDepartures = []time.Duration{7 * time.Hour, 17 * time.Hour}
	historyProblems   = [][]string{
		{tripmodel.ProblemGPSLoss},
		{tripmodel.ProblemGPSNoise},
		{tripmodel.ProblemRoadDetour},
		{tripmodel.ProblemGPSLoss, tripmodel.ProblemGPSNoise, tripmodel.ProblemRoadDetour},
	}
)

type routeFleet struct {
	route    *routemodel.Route
	vehicles []vehiclemodel.Vehicle
}

func (s *Simulator) RecordHistory(graph *roadnet.Graph) {
	if s.cfg.HistoryDays <= 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	roads := newBusRoads(graph, s.cfg.MaxSpeedKMH/3.6)
	today := s.simNow.In(surgutTime)
	midnight := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, surgutTime)
	fleets := s.fleets()
	routes := 0
	for _, fleet := range fleets {
		if fleet.route.Number == historyFailureRouteNumber {
			continue
		}
		if routes == len(historyProblems) {
			break
		}
		trips, ok := s.fleetHistory(fleet, historyProblems[routes], roads, midnight)
		if !ok {
			continue
		}
		s.history = append(s.history, trips...)
		routes++
	}
	if i := slices.IndexFunc(fleets, func(fleet routeFleet) bool {
		return fleet.route.Number == historyFailureRouteNumber
	}); i >= 0 {
		s.recordFailureHistory(fleets[i], midnight.Add(-day+historyDepartures[len(historyDepartures)-1]))
		routes++
	}
	s.logger.Info().
		Str("code", "simulator_history").
		Int("routes", routes).
		Int("trips", len(s.history)).
		Int("days", s.cfg.HistoryDays).
		Msg("Исторические рейсы для аналитики записаны")
}

func (s *Simulator) fleets() []routeFleet {
	byRoute := make(map[string]*routeFleet)
	for _, b := range s.buses {
		fleet, ok := byRoute[b.route.ID]
		if !ok {
			fleet = &routeFleet{route: b.route}
			byRoute[b.route.ID] = fleet
		}
		fleet.vehicles = append(fleet.vehicles, b.state)
	}
	fleets := make([]routeFleet, 0, len(byRoute))
	for _, fleet := range byRoute {
		if len(fleet.route.Stops) > 1 {
			fleets = append(fleets, *fleet)
		}
	}
	slices.SortFunc(fleets, func(a, b routeFleet) int {
		return cmp.Or(cmp.Compare(len(a.route.Number), len(b.route.Number)),
			cmp.Compare(a.route.Number, b.route.Number), cmp.Compare(a.route.ID, b.route.ID))
	})
	return fleets
}

func (s *Simulator) recordFailureHistory(fleet routeFleet, start time.Time) {
	route, vehicle := fleet.route, fleet.vehicles[0]
	record := tripmodel.Trip{
		Summary: tripmodel.Summary{
			ID: historyTripID(vehicle.ID, start), VehicleID: vehicle.ID, Plate: vehicle.Plate,
			RouteID: route.ID, RouteNumber: route.Number, StartedAt: start,
			Problems: []string{tripmodel.ProblemGPSLoss},
		},
		Route: route,
	}

	// Generate an explicit demonstration timetable on the route's real geometry.
	distance := 0.0
	at := start
	var distances []float64
	sample := func(speed float64) {
		position, bearing := route.Line.At(distance)
		record.Samples = append(record.Samples, tripmodel.Sample{
			At: at, Position: position, SpeedKMH: speed, Bearing: bearing,
		})
		distances = append(distances, distance)
		at = at.Add(tripmodel.SampleInterval)
	}
	travelTo := func(target float64) {
		step := historyFailureSpeedKMH / 3.6 * tripmodel.SampleInterval.Seconds()
		for distance+step < target {
			distance += step
			sample(historyFailureSpeedKMH)
		}
		distance = target
	}
	sample(0)
	// A route's first listed stop may be projected to the end of the ring.
	stops := slices.Clone(route.Stops)
	slices.SortStableFunc(stops, func(a, b routemodel.Stop) int {
		return cmp.Compare(a.Distance, b.Distance)
	})
	for _, stop := range stops {
		travelTo(stop.Distance)
		position, _ := route.Line.At(distance)
		record.Checkpoints = append(record.Checkpoints, tripmodel.Checkpoint{
			Name: stop.Name, Position: position, DistanceM: distance, Planned: at,
		})
		sample(0)
		sample(0)
	}
	travelTo(route.Length())
	finished := at
	sample(0)
	record.FinishedAt, record.ObservedAt = &finished, finished

	// Keep the time of the scheduled stop, but remove its GPS observations.
	arrival := record.Checkpoints[len(record.Checkpoints)/2].Planned
	center := int(arrival.Sub(start) / tripmodel.SampleInterval)
	margin := int(historyFailureOutageMargin / tripmodel.SampleInterval)
	first, after := max(1, center-margin), min(len(record.Samples)-1, center+margin)
	outage := tripmodel.GPSOutage{
		Start: record.Samples[first].At, End: record.Samples[after].At,
	}
	record.Samples = slices.Delete(record.Samples, first, after)
	record.Outages = []tripmodel.GPSOutage{outage}
	record.PlannedEvents = []tripmodel.PlannedEvent{{
		Kind: tripmodel.ProblemGPSLoss, From: outage.Start, To: outage.End,
		FromDistanceM: distances[first], ToDistanceM: distances[after],
	}}
	s.history = append(s.history, record)
}

func (s *Simulator) fleetHistory(fleet routeFleet, problems []string, roads busRoads, midnight time.Time) ([]tripmodel.Trip, bool) {
	var detours []detourRoute
	if slices.Contains(problems, tripmodel.ProblemRoadDetour) {
		random := rand.New(rand.NewPCG(s.seed, historySeed(fleet.route.ID, "detour")))
		detours = roads.detours(fleet.route, random)
		if len(detours) == 0 {
			return nil, false
		}
	}
	trips := make([]tripmodel.Trip, 0, s.cfg.HistoryDays*len(historyDepartures))
	for daysAgo := 1; daysAgo <= s.cfg.HistoryDays; daysAgo++ {
		for i := len(historyDepartures) - 1; i >= 0; i-- {
			start := midnight.Add(-time.Duration(daysAgo)*day + historyDepartures[i])
			vehicle := fleet.vehicles[(daysAgo*len(historyDepartures)+i)%len(fleet.vehicles)]
			random := rand.New(rand.NewPCG(s.seed, historySeed(fleet.route.ID, start.Format(time.RFC3339))))
			recorder := s.newHistoryRecorder(fleet.route, vehicle, start, problems, random)
			if len(detours) > 0 {
				recorder.useDetour(detours[random.IntN(len(detours))])
			}
			trips = append(trips, recorder.drive())
		}
	}
	return trips, true
}

func historySeed(routeID, part string) uint64 {
	hash := fnv.New64a()
	hash.Write([]byte(routeID))
	hash.Write([]byte{0})
	hash.Write([]byte(part))
	return hash.Sum64()
}

func historyTripID(vehicleID string, start time.Time) string {
	return vehicleID + "-" + strconv.FormatInt(start.UnixMilli(), 36) + "-h"
}
