package routes

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadGeoJSONReversesSingleDirectionAndMergesTerminals(t *testing.T) {
	const dataset = `{
		"type": "FeatureCollection",
		"features": [{
			"type": "Feature",
			"properties": {
				"number": "22А", "name": "Test",
				"stops": [
					{"id": 1, "name": "Start", "coordinates": [73.30, 61.25]},
					{"id": 2, "name": "Middle", "coordinates": [73.31, 61.25]},
					{"id": 3, "name": "End", "coordinates": [73.32, 61.25]}
				]
			},
			"geometry": {
				"type": "LineString",
				"coordinates": [[73.30, 61.25], [73.31, 61.25], [73.32, 61.25]]
			}
		}]
	}`
	path := filepath.Join(t.TempDir(), "routes.geojson")
	if err := os.WriteFile(path, []byte(dataset), 0o600); err != nil {
		t.Fatal(err)
	}
	built, err := LoadGeoJSON(path, []string{"22а"}, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(built) != 1 {
		t.Fatalf("got %d routes", len(built))
	}
	route := built[0]
	points := route.Line.Points
	if route.ID != "portal-22А" || route.Vehicles != 2 || len(points) != 5 ||
		points[0] != points[4] || points[1] != points[3] || len(route.SegmentSpeedMS) != len(points)-1 {
		t.Fatalf("unexpected circuit: %+v", route)
	}
	wantStops := []string{"Start", "Middle", "End", "Middle"}
	if len(route.Stops) != len(wantStops) {
		t.Fatalf("unexpected stops: %+v", route.Stops)
	}
	for i, want := range wantStops {
		if route.Stops[i].Name != want || (i > 0 && route.Stops[i].Distance <= route.Stops[i-1].Distance) {
			t.Fatalf("unexpected stops: %+v", route.Stops)
		}
	}
}
