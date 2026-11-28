package routes

import (
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"surgut-transit/internal/model"
	"surgut-transit/internal/roadnet"
	"surgut-transit/internal/service/traffic"
	"surgut-transit/internal/trafficsignal"
	"surgut-transit/pkg/geo"
	"surgut-transit/pkg/osm"
)

func TestPlannerUsesFastestRoadsAndVisitsStopsInOrder(t *testing.T) {
	graph := plannerGraph()
	a, b, c, d := graph.Points[0], graph.Points[1], graph.Points[2], graph.Points[3]
	planner := NewPlanner(graph, []osm.Stop{onRoadStop(1, a), onRoadStop(2, b)}, 60, nil, nil)

	plan, err := planner.Plan(" 11А ", []string{"1", "2"}, time.Unix(0, 0), false)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Number != "11А" || len(plan.Path) != 4 || plan.Path[1].Point != c || plan.Path[2].Point != d {
		t.Fatalf("expected the longer, faster road path: %+v", plan)
	}
	if plan.DistanceM <= geo.Distance(a, b) || plan.DurationSeconds >= geo.Distance(a, b)/3 {
		t.Fatalf("expected the fastest available road, got %.1f m in %.1f s", plan.DistanceM, plan.DurationSeconds)
	}

	planner = NewPlanner(graph, []osm.Stop{onRoadStop(1, a), onRoadStop(2, b), onRoadStop(3, c)}, 60, nil, nil)
	via, err := planner.Plan("11А", []string{"1", "3", "2"}, time.Unix(0, 0), false)
	if err != nil {
		t.Fatal(err)
	}
	if len(via.Stops) != 3 || via.Stops[1].ID != "3" || len(via.Path) != 5 ||
		via.Path[1].Point != c || via.Path[2].Point != c ||
		math.Abs(via.Path[2].Seconds-via.Path[1].Seconds-plannerDwell) > 1e-9 {
		t.Fatalf("intermediate stop does not have a continuous trajectory with dwell: %+v", via)
	}
	if via.Path[len(via.Path)-1].Seconds != via.DurationSeconds {
		t.Fatal("timeline does not end at the trip duration")
	}

	reverse, err := planner.Plan("11А", []string{"2", "1"}, time.Unix(0, 0), false)
	if err != nil {
		t.Fatal(err)
	}
	if len(reverse.Path) != 2 {
		t.Fatalf("reverse direction must not use one-way shortcut: %+v", reverse.Path)
	}
	if _, err := planner.Plan("11А", []string{"1", "unknown"}, time.Unix(0, 0), false); err == nil {
		t.Fatal("planner accepted a point outside the stop catalog")
	}
}

func TestPlannerKeepsPlatformOnRoadAndRespectsItsDirection(t *testing.T) {
	graph := plannerGraph()
	a, b := graph.Points[0], graph.Points[1]
	platform := geo.Point{Lat: a.Lat - .00012, Lon: (a.Lon + b.Lon) / 2}
	planner := NewPlanner(graph, []osm.Stop{
		onRoadStop(2, b),
		{ID: 11, Lat: platform.Lat, Lon: platform.Lon, Kind: osm.StopPlatform},
		{ID: 12, Lat: 61.5, Lon: 73.3, Kind: osm.StopPlatform},
	}, 60, nil, nil)
	if len(planner.Stops()) != 2 {
		t.Fatal("platform outside the road corridor should be excluded")
	}
	anchors := planner.lookup["11"].anchors
	if len(anchors) != 1 || anchors[0].step.From != 0 || anchors[0].step.Edge.To != 1 {
		t.Fatalf("wrong service direction for the platform: %+v", anchors)
	}
	plan, err := planner.Plan("P1", []string{"11", "2"}, time.Unix(0, 0), false)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Path) != 2 || plan.Stops[0].Position != platform ||
		plan.Path[0].Lat != a.Lat || plan.Path[0].Point != plan.Stops[0].RoadPosition ||
		plan.Path[1].Point != b {
		t.Fatalf("the trajectory must start at the road projection of the platform: %+v", plan)
	}
	graph.Out[1] = nil
	if _, err := planner.Plan("P1", []string{"2", "11"}, time.Unix(0, 0), false); err == nil {
		t.Fatal("planner should reject a route with no permitted direction of travel")
	}
}

func plannerGraph() *roadnet.Graph {
	points := []geo.Point{{Lat: 61.25, Lon: 73.30}, {Lat: 61.25, Lon: 73.31},
		{Lat: 61.251, Lon: 73.303}, {Lat: 61.251, Lon: 73.307}}
	edge := func(from, to int32, speed float64) roadnet.Edge {
		length := geo.Distance(points[from], points[to])
		return roadnet.Edge{To: to, Length: length, Cost: length, SpeedMS: speed}
	}
	return &roadnet.Graph{
		Points: points, OSMIDs: []int64{1, 2, 3, 4},
		Out: [][]roadnet.Edge{{edge(0, 1, 3), edge(0, 2, 15)}, {edge(1, 0, 3)}, {edge(2, 3, 15)}, {edge(3, 1, 15)}},
	}
}

func onRoadStop(id int64, point geo.Point) osm.Stop {
	return osm.Stop{ID: id, Lat: point.Lat, Lon: point.Lon, Kind: osm.StopPosition}
}

func TestPlannerStopsAtUnselectedPlatformsAndWaitsForGreen(t *testing.T) {
	graph := plannerGraph()
	a, b, c := graph.Points[0], graph.Points[1], graph.Points[2]
	matcher := NewSignalMatcher(graph, []osm.Node{{ID: 3, Lat: c.Lat, Lon: c.Lon}})
	planner := NewPlanner(graph, []osm.Stop{onRoadStop(1, a), onRoadStop(2, b), onRoadStop(3, c)}, 60, matcher, nil)
	firstEdge := graph.Out[0][1]
	toLine := time.Duration(math.Round((firstEdge.Length - 3) / firstEdge.SpeedMS * float64(time.Second)))
	for _, test := range []struct {
		phaseSecond int
		wait        bool
	}{{5, true}, {35, false}, {57, true}} {
		arrival := time.Unix(int64(test.phaseSecond-trafficsignal.Offset(3)), 200_000_000)
		departure := arrival.Add(-toLine)
		plan, err := planner.Plan("11А", []string{"1", "2"}, departure, false)
		if err != nil {
			t.Fatal(err)
		}
		if len(plan.Stops) != 3 || plan.Stops[1].ID != "3" {
			t.Fatalf("the intermediate stop was not collected automatically: %+v", plan.Stops)
		}
		if plan.Path[len(plan.Path)-1].Seconds != plan.DurationSeconds {
			t.Fatal("trip must end at the last timestamp")
		}
		if (len(plan.SignalWaits) > 0) != test.wait {
			t.Fatalf("phase second %d: unexpected waits %+v", test.phaseSecond, plan.SignalWaits)
		}
		for _, hold := range plan.SignalWaits {
			release := departure.Add(time.Duration(math.Round(hold.ToSeconds * float64(time.Second))))
			if !trafficsignal.Green(release, trafficsignal.Offset(3)) {
				t.Fatalf("bus resumed outside the green phase: %+v", hold)
			}
			found := false
			for i, point := range plan.Path[1:] {
				previous := plan.Path[i]
				if point.Point == hold.Position && previous.Point == hold.Position &&
					math.Abs(point.Seconds-hold.ToSeconds) < 1e-9 &&
					math.Abs(previous.Seconds-hold.FromSeconds) < 1e-9 {
					found = true
				}
			}
			if !found {
				t.Fatalf("bus remained in motion during signal wait: %+v", hold)
			}
		}
	}
}

func TestPlannerTrafficChangesTravelAndStopTimes(t *testing.T) {
	graph := plannerGraph()
	graph.WayIDs, graph.WayClasses = []int64{101}, []string{"primary"}
	a, b, c := graph.Points[0], graph.Points[1], graph.Points[2]
	profile := &traffic.Profile{ID: traffic.FallbackID}
	for i := range traffic.Slots {
		profile.Weekday[i], profile.Weekend[i] = traffic.Level{Factor: 1}, traffic.Level{Factor: 1}
	}
	profile.Weekday[32], profile.Weekday[33] = traffic.Level{Factor: .8}, traffic.Level{Factor: .8}
	profile.Weekday[72], profile.Weekday[73] = traffic.Level{Factor: .5}, traffic.Level{Factor: .5}
	profiles := traffic.NewRoadProfiles(
		traffic.Config{Enabled: true, Influence: 1, SyntheticFallback: true},
		&traffic.Catalog{Fallback: profile}, nil,
	)
	planner := NewPlanner(graph, []osm.Stop{onRoadStop(1, a), onRoadStop(2, b), onRoadStop(3, c)}, 60, nil, profiles)
	loc := time.FixedZone("Surgut", 5*3600)
	planAt := func(day, hour int, enabled bool) PlannedRoute {
		t.Helper()
		plan, err := planner.Plan("11А", []string{"1", "2"}, time.Date(2026, 11, day, hour, 0, 0, 0, loc), enabled)
		if err != nil {
			t.Fatal(err)
		}
		return plan
	}
	base := planAt(23, 18, false)
	night, morning, evening := planAt(23, 3, true), planAt(23, 8, true), planAt(23, 18, true)
	weekend := planAt(28, 18, true)
	if base.TrafficEnabled || !evening.TrafficEnabled ||
		base.DurationSeconds != night.DurationSeconds || base.DurationSeconds != weekend.DurationSeconds ||
		morning.DurationSeconds <= night.DurationSeconds || evening.DurationSeconds <= morning.DurationSeconds {
		t.Fatalf("unexpected times in traffic: baseline %.2f, night %.2f, morning %.2f, evening %.2f, weekend %.2f",
			base.DurationSeconds, night.DurationSeconds, morning.DurationSeconds, evening.DurationSeconds, weekend.DurationSeconds)
	}
	if evening.DistanceM != base.DistanceM || evening.Stops[1].Seconds <= base.Stops[1].Seconds ||
		math.Abs(evening.DurationSeconds-base.DurationSeconds-evening.TrafficDelaySeconds) > 1e-9 {
		t.Fatalf("route, stop times or measured delay are inconsistent: %+v", evening)
	}
	if last := evening.Path[len(evening.Path)-1]; last.TrafficDelaySeconds != evening.TrafficDelaySeconds {
		t.Fatalf("timeline delay differs from the report: %+v", last)
	}
}

func TestPlannerRoundTripUsesAnIndependentReturnAndOneContinuousTimeline(t *testing.T) {
	graph := plannerGraph()
	a, b, c, d := graph.Points[0], graph.Points[1], graph.Points[2], graph.Points[3]
	matcher := NewSignalMatcher(graph, []osm.Node{{ID: 1, Lat: a.Lat, Lon: a.Lon}})
	planner := NewPlanner(graph, []osm.Stop{onRoadStop(1, a), onRoadStop(2, b), onRoadStop(3, c)}, 60, matcher, nil)

	plan, err := planner.PlanRoundTrip("11А", []string{"1", "2"}, time.Unix(0, 0), false)
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, 0, len(plan.Stops))
	for _, stop := range plan.Stops {
		got = append(got, stop.ID)
	}
	if !slices.Equal(got, []string{"1", "3", "2", "1"}) {
		t.Fatalf("wrong round trip stop order: %v", got)
	}
	turn := plan.Turnaround
	if turn == nil || turn.StopIndex != 2 || turn.ArrivalSeconds != plan.Stops[2].Seconds ||
		math.Abs(turn.DepartureSeconds-turn.ArrivalSeconds-plannerDwell) > 1e-9 {
		t.Fatalf("missing terminal dwell: %+v", turn)
	}
	if at, after := plan.Path[turn.PathIndex], plan.Path[turn.PathIndex+1]; at.Point != b || after.Point != b ||
		at.Seconds != turn.ArrivalSeconds || after.Seconds != turn.DepartureSeconds || at.DistanceM != after.DistanceM {
		t.Fatalf("bus did not dwell at the exact turnaround anchor: %+v -> %+v", at, after)
	}
	outboundPoints, returnPoints := []geo.Point{}, []geo.Point{}
	for i, point := range plan.Path {
		if i > 0 && (point.Seconds <= plan.Path[i-1].Seconds || point.DistanceM < plan.Path[i-1].DistanceM) {
			t.Fatalf("timeline or distance went backwards at point %d: %+v", i, point)
		}
		if i <= turn.PathIndex {
			outboundPoints = append(outboundPoints, point.Point)
		}
		if i >= turn.PathIndex {
			returnPoints = append(returnPoints, point.Point)
		}
	}
	if !slices.Equal(slices.Compact(outboundPoints), []geo.Point{a, c, d, b}) ||
		slices.Contains(returnPoints, c) || slices.Contains(returnPoints, d) ||
		returnPoints[0] != b || returnPoints[len(returnPoints)-1] != a {
		t.Fatalf("return mirrored the one-way outbound: outbound %v return %v", outboundPoints, returnPoints)
	}
	if len(plan.SignalWaits) != 1 || plan.SignalWaits[0].FromSeconds < turn.DepartureSeconds ||
		plan.Stops[len(plan.Stops)-1].Seconds != plan.DurationSeconds ||
		plan.Path[len(plan.Path)-1].Seconds != plan.DurationSeconds {
		t.Fatalf("return signal wait or final timestamp is inconsistent: %+v", plan)
	}
	if math.Abs(plan.DistanceM-turn.DistanceM-geo.Distance(a, b)) > 1e-9 {
		t.Fatalf("wrong return distance: %+v", plan)
	}
}

func TestPlannerRoundTripUsesReversedSelectedWaypoints(t *testing.T) {
	graph := plannerGraph()
	a, b, c := graph.Points[0], graph.Points[1], graph.Points[2]
	planner := NewPlanner(graph, []osm.Stop{onRoadStop(1, a), onRoadStop(2, b), onRoadStop(3, c)}, 60, nil, nil)
	plan, err := planner.PlanRoundTrip("11А", []string{"1", "3", "2"}, time.Unix(0, 0), false)
	if err != nil {
		t.Fatal(err)
	}
	turn := plan.Turnaround
	if turn == nil || plan.Stops[turn.StopIndex].ID != "2" {
		t.Fatalf("missing turnaround at the selected terminal: %+v", plan)
	}
	returnStops := plan.Stops[turn.StopIndex+1:]
	if len(returnStops) < 2 || !slices.ContainsFunc(returnStops[:len(returnStops)-1], func(stop PlannerVisit) bool { return stop.ID == "3" }) ||
		returnStops[len(returnStops)-1].ID != "1" {
		t.Fatalf("selected waypoints were not served on the return: %+v", returnStops)
	}
}

func TestPlannerRoundTripRejectsAnUnavailableReturn(t *testing.T) {
	graph := plannerGraph()
	graph.Out[1] = nil
	a, b := graph.Points[0], graph.Points[1]
	planner := NewPlanner(graph, []osm.Stop{onRoadStop(1, a), onRoadStop(2, b)}, 60, nil, nil)
	if _, err := planner.Plan("11А", []string{"1", "2"}, time.Unix(0, 0), false); err != nil {
		t.Fatal(err)
	}
	if _, err := planner.PlanRoundTrip("11А", []string{"1", "2"}, time.Unix(0, 0), false); err == nil || !strings.Contains(err.Error(), "обратно") {
		t.Fatalf("expected an explicit missing return, got %v", err)
	}
}

func TestPlannerRoundTripAppliesTrafficToTheReturnDirection(t *testing.T) {
	graph := plannerGraph()
	graph.WayIDs, graph.WayClasses = []int64{101}, []string{"primary"}
	a, b := graph.Points[0], graph.Points[1]
	profile := &traffic.Profile{ID: "return"}
	for i := range traffic.Slots {
		profile.Weekday[i], profile.Weekend[i] = traffic.Level{Factor: .5}, traffic.Level{Factor: .5}
	}
	profiles := traffic.NewRoadProfiles(
		traffic.Config{Enabled: true, Influence: 1},
		&traffic.Catalog{},
		map[model.EdgeID]*traffic.Profile{{Way: 101, From: 2, To: 1}: profile},
	)
	planner := NewPlanner(graph, []osm.Stop{onRoadStop(1, a), onRoadStop(2, b)}, 60, nil, profiles)
	departure := time.Unix(0, 0)
	stops := []string{"1", "2"}
	base, err := planner.PlanRoundTrip("11А", stops, departure, false)
	if err != nil {
		t.Fatal(err)
	}
	withTraffic, err := planner.PlanRoundTrip("11А", stops, departure, true)
	if err != nil {
		t.Fatal(err)
	}
	if base.Turnaround.ArrivalSeconds != withTraffic.Turnaround.ArrivalSeconds ||
		base.Turnaround.DepartureSeconds != withTraffic.Turnaround.DepartureSeconds ||
		!withTraffic.TrafficEnabled || withTraffic.TrafficDelaySeconds <= 0 ||
		math.Abs(withTraffic.DurationSeconds-base.DurationSeconds-withTraffic.TrafficDelaySeconds) > 1e-9 {
		t.Fatalf("expected delay only after the turnaround: base %+v, traffic %+v", base, withTraffic)
	}
}

func TestPlannerRoundTripKeepsTurnRestrictionAcrossTerminus(t *testing.T) {
	points := map[int64]geo.Point{
		1: {Lat: 61.25, Lon: 73.390},
		2: {Lat: 61.251, Lon: 73.390},
		3: {Lat: 61.251, Lon: 73.394},
	}
	data := &osm.Data{Nodes: make(map[int64]osm.Node)}
	for id, point := range points {
		data.Nodes[id] = osm.Node{ID: id, Lat: point.Lat, Lon: point.Lon}
	}
	data.Ways = []osm.Way{
		{ID: 11, Nodes: []int64{1, 2}, Tags: map[string]string{"highway": "primary"}},
		{ID: 12, Nodes: []int64{2, 3}, Tags: map[string]string{"highway": "primary", "oneway": "yes"}},
		{ID: 13, Nodes: []int64{3, 1}, Tags: map[string]string{"highway": "primary", "oneway": "yes"}},
	}
	data.TurnRestrictions = []osm.TurnRestriction{
		{ID: 21, From: []int64{11}, ViaNode: 2, To: []int64{11}, Tags: map[string]string{"restriction:bus": "no_u_turn"}},
	}
	graph, err := roadnet.BuildBus(data, geo.BBox{South: 61, North: 62, West: 73, East: 74})
	if err != nil {
		t.Fatal(err)
	}
	planner := NewPlanner(graph, []osm.Stop{
		{ID: 1, Name: "Начало", Kind: osm.StopPosition},
		{ID: 2, Name: "Конечная", Kind: osm.StopPosition},
	}, 60, nil, nil)
	plan, err := planner.PlanRoundTrip("A", []string{"1", "2"}, time.Unix(0, 0), false)
	if err != nil {
		t.Fatal(err)
	}
	var detoured bool
	for _, point := range plan.Path[plan.Turnaround.PathIndex+1:] {
		if point.Point == points[3] {
			detoured = true
		}
	}
	if !detoured {
		t.Fatalf("return route violated the no U-turn restriction at the terminus: %+v", plan.Path)
	}
}
