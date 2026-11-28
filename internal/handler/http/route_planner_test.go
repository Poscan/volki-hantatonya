package http

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"surgut-transit/internal/roadnet"
	routesvc "surgut-transit/internal/service/routes"
	"surgut-transit/pkg/geo"
	"surgut-transit/pkg/grpc/server"
	"surgut-transit/pkg/osm"
)

func TestSimulationRouteReturnsAlongPermittedBusRoads(t *testing.T) {
	a := osm.Node{ID: 1, Lat: 61.25, Lon: 73.30}
	b := osm.Node{ID: 2, Lat: 61.25, Lon: 73.31}
	c := osm.Node{ID: 3, Lat: 61.26, Lon: 73.305}
	road := func(id, from, to int64, bus string) osm.Way {
		tags := map[string]string{"highway": "primary", "oneway": "yes"}
		if bus != "" {
			tags["bus"] = bus
		}
		return osm.Way{ID: id, Nodes: []int64{from, to}, Tags: tags}
	}
	data := &osm.Data{
		Nodes: map[int64]osm.Node{1: a, 2: b, 3: c},
		Ways:  []osm.Way{road(11, 1, 2, ""), road(12, 2, 1, "no"), road(13, 2, 3, ""), road(14, 3, 1, ""), road(15, 2, 1, "")},
		TurnRestrictions: []osm.TurnRestriction{
			{ID: 20, From: []int64{11}, ViaNode: 2, To: []int64{15},
				Tags: map[string]string{"type": "restriction", "restriction": "no_u_turn"}},
		},
		Stops: []osm.Stop{
			{ID: a.ID, Lat: a.Lat, Lon: a.Lon, Name: "Начало", Kind: osm.StopPosition},
			{ID: b.ID, Lat: b.Lat, Lon: b.Lon, Name: "Разворот", Kind: osm.StopPosition},
		},
	}
	graph, err := roadnet.BuildBus(data, geo.BBox{South: 61, North: 62, West: 73, East: 74})
	if err != nil {
		t.Fatal(err)
	}
	if graph.TurnRestrictionCount() != 1 {
		t.Fatal("expected a turn restriction for the bus at the final stop")
	}
	mux := server.NewGatewayMux()
	planner := NewRoutePlanner(routesvc.NewPlanner(graph, data.Stops, 60, nil, nil), true)
	if err := planner.RegisterGateway(t.Context(), mux, "", nil); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/v1/simulation/route", strings.NewReader(
		`{"number":"11А","stopIds":["1","2"],"departureAt":"2026-11-28T08:00:00+05:00"}`))
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("round-trip status %d: %s", response.Code, response.Body.String())
	}
	var plan routesvc.PlannedRoute
	if err := json.NewDecoder(response.Body).Decode(&plan); err != nil {
		t.Fatal(err)
	}
	if len(plan.Stops) != 3 || plan.Stops[0].ID != "1" || plan.Stops[1].ID != "2" || plan.Stops[2].ID != "1" {
		t.Fatalf("unexpected round-trip stops: %+v", plan.Stops)
	}
	if len(plan.Path) < 4 || plan.Path[0].Point != plan.Path[len(plan.Path)-1].Point {
		t.Fatalf("route must return to the starting point: %+v", plan.Path)
	}
	for i, point := range plan.Path {
		if i > 0 && point.Seconds <= plan.Path[i-1].Seconds {
			t.Fatalf("round trip does not have a single continuous timeline: %+v", plan.Path)
		}
	}
	for _, point := range plan.Path {
		if point.Lat == c.Lat && point.Lon == c.Lon && point.Seconds > plan.Stops[1].Seconds {
			return
		}
	}
	t.Fatalf("return route used the bus-prohibited shortcut: %+v", plan.Path)
}

func TestSimulationRouteUnavailableWithoutTurnData(t *testing.T) {
	mux := server.NewGatewayMux()
	if err := NewRoutePlanner(nil, false).RegisterGateway(t.Context(), mux, "", nil); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/v1/simulation/route", strings.NewReader(`{}`))
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusServiceUnavailable)
	}
}
