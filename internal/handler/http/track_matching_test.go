package http

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"surgut-transit/internal/repository/runhistory"
	"surgut-transit/internal/service/assessment"
	"surgut-transit/internal/service/trackmatch"
	"surgut-transit/pkg/geo"
	"surgut-transit/pkg/grpc/gateway"
	"surgut-transit/pkg/grpc/server"
)

func TestTrackMatchingThroughGateway(t *testing.T) {
	var calls atomic.Int32
	osrm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if !strings.HasSuffix(r.URL.Path, "/73.350000,61.250000;73.350100,61.250000") {
			t.Errorf("OSRM received the wrong trip: %s", r.URL.Path)
		}
		_, _ = fmt.Fprint(w, `{"code":"Ok","tracepoints":[{"location":[73.35,61.25],"matchings_index":0},{"location":[73.3501,61.25],"matchings_index":0}],"matchings":[{"confidence":0.9,"geometry":{"type":"LineString","coordinates":[[73.35,61.25],[73.3501,61.25]]}}]}`)
	}))
	defer osrm.Close()
	matcher, err := trackmatch.New(trackmatch.Config{URL: osrm.URL})
	if err != nil {
		t.Fatal(err)
	}
	store, err := runhistory.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const runID = "AAAAAAAAAAAAAAAAAAAAAAAAAA"
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	raw := []assessment.Sample{
		{At: at, Position: geo.Point{Lat: 61.25, Lon: 73.35}},
		{At: at.Add(5 * time.Second), Position: geo.Point{Lat: 61.25, Lon: 73.3501}},
	}
	run := assessment.Run{
		RunSummary: assessment.RunSummary{ID: runID, CompletedAt: at, TripCount: 2},
		Trips: []assessment.RunTrip{
			{Plan: assessment.TripPlan{ID: "other"}, Comparison: &assessment.Comparison{}},
			{Plan: assessment.TripPlan{ID: "selected"}, Samples: raw, Comparison: &assessment.Comparison{}, Report: assessment.Report{Passed: true}},
		},
	}
	if err := store.Save(run); err != nil || calls.Load() != 0 {
		t.Fatalf("save error=%v OSRM calls=%d", err, calls.Load())
	}

	log := zerolog.Nop()
	makeMux := func(client *trackmatch.Client) http.Handler {
		mux := server.NewGatewayMux()
		services := gateway.NewPrefixGateway("/api", NewTrackMatching(client, store, &log))
		if err := services.RegisterGateway(t.Context(), mux, "", nil); err != nil {
			t.Fatal(err)
		}
		return mux
	}
	mux := makeMux(matcher)

	const samplesPath = "/api/v1/demo/track-match"
	const tripPath = "/api/v1/demo/runs/" + runID + "/trips/"
	payload, err := json.Marshal(map[string]any{"samples": raw})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		handler http.Handler
		method  string
		path    string
		body    []byte
		code    int
		status  string
	}{
		{mux, http.MethodGet, tripPath + "missing/track-match", nil, http.StatusNotFound, ""},
		{mux, http.MethodGet, tripPath + "selected/track-match", nil, http.StatusOK, "matched"},
		{mux, http.MethodPost, samplesPath, payload, http.StatusOK, "matched"},
		{mux, http.MethodPost, samplesPath, []byte(`{"samples":[]} {}`), http.StatusBadRequest, ""},
		{mux, http.MethodPost, samplesPath, bytes.Repeat([]byte(" "), 3<<20), http.StatusRequestEntityTooLarge, ""},
		{makeMux(nil), http.MethodPost, samplesPath, payload, http.StatusOK, "disabled"},
	} {
		response := httptest.NewRecorder()
		tc.handler.ServeHTTP(response, httptest.NewRequest(tc.method, tc.path, bytes.NewReader(tc.body)))
		if response.Code != tc.code {
			t.Errorf("%s %s: status=%d body=%s", tc.method, tc.path, response.Code, response.Body)
			continue
		}
		if tc.status == "" {
			continue
		}
		var result trackmatch.Result
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil ||
			result.Status != tc.status || result.Total != len(raw) ||
			(tc.status == "matched" && (result.Matched != len(raw) || len(result.Segments) != 1)) {
			t.Errorf("result=%+v err=%v", result, err)
		}
	}
	saved, err := store.Get(runID)
	if err != nil || !reflect.DeepEqual(saved, run) || calls.Load() != 2 {
		t.Fatalf("archived snapshot changed or unexpected OSRM calls: err=%v calls=%d", err, calls.Load())
	}
}
