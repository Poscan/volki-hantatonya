package http

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"surgut-transit/internal/service/planner"
)

func TestStopsIncludesConvoyBounds(t *testing.T) {
	handler := NewPlannerAPIHandler(nil, &planner.Service{})
	response := httptest.NewRecorder()
	handler.stops(response, nil, nil)

	var data map[string]json.RawMessage
	if err := json.Unmarshal(response.Body.Bytes(), &data); err != nil {
		t.Fatal(err)
	}
	bounds := map[string]int{
		"minBuses": planner.MinBuses, "maxBuses": planner.MaxBuses,
		"minIntervalSeconds": planner.MinIntervalSeconds, "maxIntervalSeconds": planner.MaxIntervalSeconds,
	}
	for key, want := range bounds {
		var got int
		if err := json.Unmarshal(data[key], &got); err != nil {
			t.Errorf("%s: %v", key, err)
		} else if got != want {
			t.Errorf("%s = %d, want %d", key, got, want)
		}
	}
}
