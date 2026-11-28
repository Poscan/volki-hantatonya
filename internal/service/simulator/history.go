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
	maxTripDuration = 4 * time.Hour
	day             = 24 * time.Hour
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
	routes := 0
	for _, fleet := range s.fleets() {
		if routes == len(historyProblems) {
			break
		}
		trips, ok := s.fleetHistory(fleet, historyProblems[routes], roads)
		if !ok {
			continue
		}
		s.history = append(s.history, trips...)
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

func (s *Simulator) fleetHistory(fleet routeFleet, problems []string, roads busRoads) ([]tripmodel.Trip, bool) {
	var detours []detourRoute
	if slices.Contains(problems, tripmodel.ProblemRoadDetour) {
		random := rand.New(rand.NewPCG(s.seed, historySeed(fleet.route.ID, "detour")))
		detours = roads.detours(fleet.route, random)
		if len(detours) == 0 {
			return nil, false
		}
	}
	today := s.simNow.In(surgutTime)
	midnight := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, surgutTime)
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
