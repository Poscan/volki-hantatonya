package simulator

import (
	"testing"
	"time"

	"github.com/rs/zerolog"

	"surgut-transit/internal/model"
	"surgut-transit/internal/repository/memory"
	"surgut-transit/pkg/geo"
)

// straightRoute — прямая ~1.1 км туда и обратно с остановками на концах.
func straightRoute() *model.Route {
	a := geo.Point{Lat: 61.25, Lon: 73.30}
	b := geo.Point{Lat: 61.26, Lon: 73.30}
	line := geo.NewPolyline([]geo.Point{a, b, a})
	half := line.Cum[1]

	return &model.Route{
		ID: "r", Number: "1", Line: line,
		SegmentSpeedMS: []float64{50 / 3.6, 50 / 3.6},
		SegmentStreet:  []string{"x", "x"},
		Stops: []model.Stop{
			{ID: "s1", Distance: 0, Position: a},
			{ID: "s2", Distance: half, Position: b},
		},
		Vehicles: 1,
	}
}

func TestBusDrivesStopsAndLaps(t *testing.T) {
	routes := memory.NewRouteRepository()
	route := straightRoute()
	routes.Save(route)
	vehicles := memory.NewVehicleRepository()
	logger := zerolog.Nop()

	sim := New(Config{Tick: time.Second, DwellMin: 5 * time.Second, DwellMax: 5 * time.Second}, routes, vehicles, "86", &logger)

	sawMoving, sawStopAtFar, maxSpeed := false, false, 0.0
	for range 600 {
		sim.Step(1)
		sim.publish(time.Now())
		v := vehicles.FindAll("")[0]
		if v.Status == model.VehicleMoving && v.SpeedMS > 0 {
			sawMoving = true
		}
		if v.Status == model.VehicleAtStop && v.NextStop == 1 {
			sawStopAtFar = true
			if d := geo.Distance(v.Position, route.Stops[1].Position); d > 1 {
				t.Fatalf("stopped %.1f m away from the stop", d)
			}
		}
		maxSpeed = max(maxSpeed, v.SpeedMS)
		if v.Laps > 0 {
			break
		}
	}

	v := vehicles.FindAll("")[0]
	if !sawMoving || !sawStopAtFar {
		t.Fatalf("moving=%v stopAtFar=%v", sawMoving, sawStopAtFar)
	}
	if v.Laps == 0 {
		t.Fatalf("bus did not finish a lap, distance %.0f of %.0f", v.Distance, route.Length())
	}
	if maxSpeed*3.6 > 60.5 {
		t.Fatalf("max speed %.1f km/h exceeds the limit", maxSpeed*3.6)
	}
	if v.Plate == "" {
		t.Fatal("plate is empty")
	}
}

func TestSubscribeGetsSnapshots(t *testing.T) {
	routes := memory.NewRouteRepository()
	routes.Save(straightRoute())
	logger := zerolog.Nop()
	sim := New(Config{}, routes, memory.NewVehicleRepository(), "86", &logger)

	ch, cancel := sim.Subscribe()
	first := <-ch
	if len(first.Vehicles) != 1 {
		t.Fatalf("first snapshot has %d vehicles", len(first.Vehicles))
	}

	sim.Step(1)
	sim.publish(time.Now())
	select {
	case snap := <-ch:
		if len(snap.Vehicles) != 1 {
			t.Fatalf("snapshot has %d vehicles", len(snap.Vehicles))
		}
	case <-time.After(time.Second):
		t.Fatal("no snapshot after publish")
	}

	cancel()
	cancel() // повторная отписка безопасна
	if _, ok := <-ch; ok {
		t.Fatal("channel must be closed after cancel")
	}
}
