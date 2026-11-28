package simulator

import (
	"testing"
	"time"

	"github.com/rs/zerolog"

	"surgut-transit/internal/model"
	"surgut-transit/internal/repository/memory"
)

func TestLiveGPSLossHoldsLastObservationWhileBusContinues(t *testing.T) {
	routes := memory.NewRouteRepository()
	routes.Save(straightRoute())
	log := zerolog.Nop()
	cfg := Config{RandomGPSGaps: true, Seed: 42, DwellMin: 5 * time.Second, DwellMax: 5 * time.Second}
	vehicles := memory.NewVehicleRepository()
	sim := New(cfg, routes, vehicles, "86", &log)
	replica := New(cfg, routes, memory.NewVehicleRepository(), "86", &log)
	start := sim.simNow
	window := sim.buses[0].gpsLoss
	otherWindow := replica.buses[0].gpsLoss
	if window.start.Sub(start) != otherWindow.start.Sub(replica.simNow) ||
		window.end.Sub(window.start) != otherWindow.end.Sub(otherWindow.start) {
		t.Fatal("GPS window depends on more than the seed and simulator time")
	}

	var held model.Vehicle
	sawLoss, sawMotion, sawRecovery := false, false, false
	last := vehicles.FindAll("")[0]
	for step := 1; step <= 95; step++ {
		sim.Step(1)
		now := start.Add(time.Duration(step) * time.Second)
		sim.publish(now)
		state := vehicles.FindAll("")[0]
		expected := !now.Before(window.start) && now.Before(window.end)
		if state.GPSUnavailable != expected {
			t.Fatalf("GPS availability at %d: %+v", step, state)
		}
		if state.GPSUnavailable {
			if !sawLoss {
				held = last
			}
			sawLoss = true
			if state.Position != held.Position || state.Bearing != held.Bearing || state.Distance != held.Distance {
				t.Fatalf("stale observation changed at %d: %+v", step, state)
			}
			if sim.buses[0].state.Position != held.Position {
				sawMotion = true
			}
		} else if sawLoss {
			sawRecovery = state.Position == sim.buses[0].state.Position && state.Position != held.Position
			break
		}
		last = state
	}
	if !sawLoss || !sawMotion || !sawRecovery {
		t.Fatalf("loss = %t, motion during loss = %t, recovery = %t", sawLoss, sawMotion, sawRecovery)
	}
}
