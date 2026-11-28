package simulator

import (
	"math"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"surgut-transit/internal/model"
	"surgut-transit/internal/repository/memory"
	"surgut-transit/internal/service/traffic"
)

func TestTrafficChangesSpeedAcrossEdges(t *testing.T) {
	route, catalog, approved := trafficFixture()
	clock := "2026-11-23T08:00:00+05:00"
	makeBus := func(enabled bool, influence float64) (*Simulator, *bus) {
		cfg := Config{StartAt: clock, Traffic: traffic.NewNetwork(
			traffic.Config{Enabled: enabled, Influence: influence}, catalog, approved, []*model.Route{route},
		)}
		sim := simulatorWithRoute(route, cfg)
		return sim, sim.buses[0]
	}
	sim, bus := makeBus(true, 1)
	for range 20 {
		sim.Step(1)
	}
	if want := 5 * bus.temper; math.Abs(bus.state.SpeedMS-want) > 1e-9 {
		t.Fatalf("traffic limit %.2f, want %.2f", bus.state.SpeedMS, want)
	}
	for i := 0; i < 400 && bus.state.Distance < route.Line.Cum[1]; i++ {
		sim.Step(1)
	}
	if bus.state.Distance < route.Line.Cum[1] {
		t.Fatal("bus did not reach the next segment")
	}
	for range 15 {
		sim.Step(1)
	}
	if want := 10 * bus.temper; math.Abs(bus.state.SpeedMS-want) > 1e-9 {
		t.Fatalf("unmatched segment speed %.2f, want %.2f", bus.state.SpeedMS, want)
	}
	for _, test := range []struct {
		enabled             bool
		influence, expected float64
	}{
		{false, 1, 10}, {true, 0, 10}, {true, .5, 7.5}, {true, 2, .5},
	} {
		sim, bus := makeBus(test.enabled, test.influence)
		for range 20 {
			sim.Step(1)
		}
		if want := test.expected * bus.temper; math.Abs(bus.state.SpeedMS-want) > 1e-9 {
			t.Errorf("enabled=%v influence=%.2f: speed %.2f, want %.2f", test.enabled, test.influence, bus.state.SpeedMS, want)
		}
	}
}

func TestTrafficMoves100BusesReproducibly(t *testing.T) {
	route, catalog, approved := trafficFixture()
	route.Vehicles = 111
	network := traffic.NewNetwork(traffic.Config{Enabled: true, Influence: 1}, catalog, approved, []*model.Route{route})
	cfg := Config{StartAt: "2026-11-23T08:00:00+05:00", Seed: 42, Traffic: network}
	a, b := simulatorWithRoute(route, cfg), simulatorWithRoute(route, cfg)
	done := make(chan Snapshot, 2)
	for _, sim := range []*Simulator{a, b} {
		go func() {
			var snapshot Snapshot
			for range 45 {
				snapshot = sim.Advance(time.Second)
			}
			done <- snapshot
		}()
	}
	first, second := <-done, <-done
	if !first.SimulationAt.Equal(second.SimulationAt) || len(first.Vehicles) != 111 || len(second.Vehicles) != 111 {
		t.Fatal("unexpected fleet size or simulation clock")
	}
	for i, vehicle := range first.Vehicles {
		expected := second.Vehicles[i]
		vehicle.UpdatedAt, expected.UpdatedAt = time.Time{}, time.Time{}
		if vehicle.SpeedMS <= 0 || vehicle != expected {
			t.Fatalf("bus %d did not move reproducibly: %+v vs %+v", i, vehicle, expected)
		}
	}
}

func trafficFixture() (*model.Route, *traffic.Catalog, map[model.EdgeID]*traffic.Profile) {
	route := straightRoute()
	route.Stops = nil
	route.SegmentSpeedMS = []float64{10, 10}
	first := model.EdgeID{Way: 10, From: 1, To: 2}
	route.SegmentRoads = []model.RoadEdge{
		{ID: first, Highway: "primary"},
		{ID: model.EdgeID{Way: 10, From: 2, To: 1}, Highway: "primary"},
	}
	profile := &traffic.Profile{ID: "test"}
	for slot := range traffic.Slots {
		profile.Weekday[slot] = traffic.Level{Factor: .5, Load: 1}
		profile.Weekend[slot] = traffic.Level{Factor: .5, Load: 1}
	}
	return route, &traffic.Catalog{Profiles: map[string]*traffic.Profile{"test": profile}}, map[model.EdgeID]*traffic.Profile{first: profile}
}

func simulatorWithRoute(route *model.Route, cfg Config) *Simulator {
	routes := memory.NewRouteRepository()
	routes.Save(route)
	log := zerolog.Nop()
	return New(cfg, routes, memory.NewVehicleRepository(), "86", &log)
}
