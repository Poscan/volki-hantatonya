package simulator

import (
	"testing"
	"time"

	"github.com/rs/zerolog"

	"surgut-transit/internal/repository/memory"
)

func TestTripHistoryFollowsLapsAndGPS(t *testing.T) {
	routes := memory.NewRouteRepository()
	routes.Save(straightRoute())
	log := zerolog.Nop()
	sim := New(Config{}, routes, memory.NewVehicleRepository(), "86", &log)
	first := sim.Trips()[0]
	bus := sim.buses[0]
	initial := sim.simNow

	lost := bus.state
	lost.GPSUnavailable = true
	sim.recordTrip(bus, lost, initial.Add(time.Second))
	sim.recordTrip(bus, lost, initial.Add(25*time.Second))
	trip, _ := sim.Trip(first.ID)
	if len(trip.Samples) != 1 || len(trip.Outages) != 1 || !trip.Outages[0].End.Equal(initial.Add(25*time.Second)) {
		t.Fatalf("GPS outage should not record frozen positions: %+v", trip)
	}
	sim.recordTrip(bus, bus.state, initial.Add(26*time.Second))
	trip, _ = sim.Trip(first.ID)
	if len(trip.Samples) != 2 || !trip.Outages[0].End.Equal(initial.Add(26*time.Second)) {
		t.Fatalf("GPS recovery should immediately record a sample: %+v", trip)
	}

	for lap := 1; lap <= 3; lap++ {
		bus.state.Laps = lap
		sim.recordTrip(bus, bus.state, initial.Add(time.Duration(lap)*time.Minute))
		if lap == 1 {
			trip, _ = sim.Trip(first.ID)
			if trip.FinishedAt == nil || !trip.FinishedAt.Equal(initial.Add(time.Minute)) {
				t.Fatalf("first lap did not complete: %+v", trip)
			}
		}
	}
	trips := sim.Trips()
	if len(trips) != 3 || trips[0].FinishedAt != nil || trips[1].FinishedAt == nil || trips[2].FinishedAt == nil {
		t.Fatalf("expected current lap and the two most recent completed laps: %+v", trips)
	}
	if _, found := sim.Trip(first.ID); found {
		t.Fatal("oldest completed lap should be evicted")
	}
}
