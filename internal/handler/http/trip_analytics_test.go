package http

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rs/zerolog"

	"surgut-transit/internal/model"
	"surgut-transit/internal/repository/memory"
	"surgut-transit/internal/service/simulator"
	"surgut-transit/pkg/geo"
	"surgut-transit/pkg/grpc/server"
)

func TestSimulationAnalyticsUsesMapSimulator(t *testing.T) {
	a := geo.Point{Lat: 61.24, Lon: 73.40}
	b := geo.Point{Lat: 61.24, Lon: 73.41}
	line := geo.NewPolyline([]geo.Point{a, b, a})
	routes := memory.NewRouteRepository()
	routes.Save(&model.Route{
		ID: "route", Number: "11", Line: line, SegmentSpeedMS: []float64{10, 10}, Vehicles: 2,
		Stops: []model.Stop{{Name: "Start", Distance: 0}, {Name: "Turn", Distance: line.Cum[1]}},
	})
	log := zerolog.Nop()
	sim := simulator.New(simulator.Config{}, routes, memory.NewVehicleRepository(), "86", &log)
	mux := server.NewGatewayMux()
	if err := NewSimulationAnalytics(sim).RegisterGateway(t.Context(), mux, "", nil); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(mux)
	defer srv.Close()
	path := srv.URL + "/api/v1/simulation/trips"
	var list struct{ Trips []simulator.TripSummary }
	body, _ := runResponse(t, srv.Client(), path, http.StatusOK)
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatal(err)
	}
	snapshot := sim.CurrentSnapshot()
	if len(list.Trips) != 2 || list.Trips[0].VehicleID != snapshot.Vehicles[0].ID ||
		list.Trips[0].Plate != snapshot.Vehicles[0].Plate || list.Trips[0].Partial ||
		!list.Trips[1].Partial || list.Trips[0].RouteNumber != "11" {
		t.Fatalf("unexpected simulator trip list: %+v", list.Trips)
	}

	var detail simulationTripAnalytics
	body, _ = runResponse(t, srv.Client(), path+"/"+list.Trips[0].ID, http.StatusOK)
	if err := json.Unmarshal(body, &detail); err != nil {
		t.Fatal(err)
	}
	if detail.ID != list.Trips[0].ID || !detail.FirstObservedAt.Equal(snapshot.SimulationAt) ||
		detail.Report.Passed || detail.Report.ThresholdM != 100 || len(detail.Report.Stops) != 2 ||
		len(detail.Telemetry) != 1 || detail.Telemetry[0].DistanceM != 0 {
		t.Fatalf("unexpected simulator trip detail: %+v", detail)
	}
	runResponse(t, srv.Client(), path+"/missing", http.StatusNotFound)
}
