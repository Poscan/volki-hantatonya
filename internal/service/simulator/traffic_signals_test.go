package simulator

import (
	"testing"
	"time"

	"github.com/rs/zerolog"

	"surgut-transit/internal/model"
	"surgut-transit/internal/repository/memory"
)

func TestTrafficSignalWaitAndResume(t *testing.T) {
	for _, tc := range []struct {
		name  string
		start int64
		wait  float64
	}{
		{name: "red", start: 9, wait: 19},
		{name: "yellow", start: 55, wait: 33},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sim, b := signalTestBus(t, tc.start, false)
			sim.Step(1)
			hold := b.state
			if hold.Status != model.VehicleAtSignal || hold.Distance != 30 || hold.SpeedMS != 0 {
				t.Fatalf("arrival: %+v", hold)
			}

			sim.Step(tc.wait)
			sim.publish(time.Now())
			snap := sim.CurrentSnapshot()
			if !snap.SimulationAt.Equal(sim.simNow) || snap.Vehicles[0].Position != hold.Position ||
				snap.Vehicles[0].Status != model.VehicleAtSignal {
				t.Fatalf("waiting: %+v", snap)
			}

			sim.Step(1)
			if b.state.Status != model.VehicleMoving || b.state.SpeedMS <= 0 || b.state.Distance <= hold.Distance {
				t.Fatalf("departure on green: %+v", b.state)
			}
		})
	}
}

func TestTrafficSignalAcceleratedStepAndRepeatedPass(t *testing.T) {
	sim, b := signalTestBus(t, 28, false)
	sim.Step(28) // reaches the signal on red, passes on green, ends on yellow
	if b.state.Distance <= 30 || b.state.Status != model.VehicleMoving {
		t.Fatalf("green phase within a single frame was missed: %+v", b.state)
	}

	last := b.route.Length() - 30
	sim.simNow = time.Unix(58, 0)
	b.state.Distance, b.state.SpeedMS = last-2, 8
	sim.Step(1)
	if b.state.Distance != last || b.state.Status != model.VehicleAtSignal {
		t.Fatalf("return pass: %+v", b.state)
	}

	b.route.Signals[0].Distance = 0
	sim.simNow = time.Unix(60, 0)
	b.state.Distance, b.state.SpeedMS = b.route.Length()-2, 8
	sim.Step(1)
	if b.state.Distance != 0 || b.state.Laps != 1 || b.state.Status != model.VehicleAtSignal {
		t.Fatalf("lap boundary: %+v", b.state)
	}
	sim.Step(28)
	if b.state.Distance != 0 || b.state.Laps != 1 {
		t.Fatalf("waiting at the lap boundary: %+v", b.state)
	}
	sim.Step(1)
	if b.state.Distance <= 0 || b.state.Laps != 1 || b.state.Status != model.VehicleMoving {
		t.Fatalf("resumption at the lap boundary: %+v", b.state)
	}
}

func TestTrafficSignalDuringGPSLoss(t *testing.T) {
	sim, b := signalTestBus(t, 27, true)
	sim.gps.nextRound = time.Unix(100, 0)
	b.gpsLoss = gpsLoss{start: time.Unix(29, 0), end: time.Unix(33, 0)}
	// This is the last observation just short of the signal.
	sim.place(b, sim.simNow)
	sim.publish(time.Now())
	last := sim.CurrentSnapshot().Vehicles[0]

	sim.Step(2)
	sim.publish(time.Now())
	if b.state.Status != model.VehicleAtSignal {
		t.Fatalf("the actual bus did not stop during GPS loss: %+v", b.state)
	}
	sim.Step(3)
	sim.publish(time.Now())
	lost := sim.CurrentSnapshot()
	if !lost.Vehicles[0].GPSUnavailable || lost.Vehicles[0].Position != last.Position ||
		!lost.SimulationAt.Equal(time.Unix(32, 0)) || b.state.Distance <= 30 {
		t.Fatalf("GPS loss: observed=%+v actual=%+v", lost, b.state)
	}
	sim.Step(1)
	sim.publish(time.Now())
	restored := sim.CurrentSnapshot().Vehicles[0]
	if restored.GPSUnavailable || restored.Position != b.state.Position || restored.Position == last.Position {
		t.Fatalf("GPS recovery: %+v", restored)
	}
}

func signalTestBus(t *testing.T, second int64, gps bool) (*Simulator, *bus) {
	t.Helper()
	route := straightRoute()
	route.Stops = nil
	route.Signals = []model.SignalPass{{Distance: 30}, {Distance: route.Length() - 30}}
	routes := memory.NewRouteRepository()
	routes.Save(route)
	log := zerolog.Nop()
	sim := New(Config{RandomGPSGaps: gps}, routes, memory.NewVehicleRepository(), "86", &log)
	sim.simNow = time.Unix(second, 0)
	b := sim.buses[0]
	b.state.Distance, b.state.SpeedMS = 28, 8
	return sim, b
}
