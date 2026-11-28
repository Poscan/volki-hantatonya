package http

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"github.com/rs/zerolog"

	"surgut-transit/internal/model"
	"surgut-transit/internal/repository/memory"
	"surgut-transit/internal/repository/runhistory"
	"surgut-transit/internal/service/assessment"
	"surgut-transit/pkg/geo"
)

func TestDemoTripGatewayReturnsRawTelemetryAndGPSGaps(t *testing.T) {
	line := geo.NewPolyline([]geo.Point{
		{Lat: 61.25, Lon: 73.35}, {Lat: 61.25, Lon: 73.37},
		{Lat: 61.26, Lon: 73.37}, {Lat: 61.26, Lon: 73.35},
		{Lat: 61.25, Lon: 73.35},
	})
	routes := memory.NewRouteRepository()
	routes.Save(&model.Route{ID: "42", Line: line})
	store, err := runhistory.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	log := zerolog.Nop()
	mux := runtime.NewServeMux()
	if err := NewDemo(routes, store, &log, nil).RegisterGateway(t.Context(), mux, "", nil); err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/demo/trip?route_id=42&scenario=incidents&threshold_m=80", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d, body=%s", recorder.Code, recorder.Body)
	}
	var trip assessment.Trip
	if err := json.Unmarshal(recorder.Body.Bytes(), &trip); err != nil {
		t.Fatal(err)
	}
	report := trip.Report
	if report.ThresholdM != 80 || report.MinDeviationSeconds != 10 || report.EarlySeconds != 30 ||
		report.LateSeconds != 60 || report.MinStopFraction != 1 || len(report.Deviations) != 0 || len(report.Gaps) != 1 {
		t.Fatalf("unexpected report: %+v", report)
	}
	gap := report.Gaps[0]
	if gap.BeforeIndex < 0 || gap.AfterIndex != gap.BeforeIndex+1 || gap.AfterIndex >= len(trip.Telemetry) ||
		!gap.From.Equal(trip.Telemetry[gap.BeforeIndex].At) || !gap.To.Equal(trip.Telemetry[gap.AfterIndex].At) ||
		gap.To.Sub(gap.From) <= assessment.MaxSampleGap {
		t.Fatalf("gap must refer to adjacent raw observations: %+v", gap)
	}
	spike := -1
	for _, event := range trip.Injected {
		if event.Kind == "gps_spike" {
			for i, sample := range trip.Telemetry {
				if sample.At.Equal(event.From) {
					spike = i
					break
				}
			}
		}
	}
	if spike <= 0 || geo.Distance(trip.Telemetry[spike-1].Position, trip.Telemetry[spike].Position) < 300 {
		t.Fatal("raw GPS spike is missing from telemetry")
	}
	for _, deviation := range report.Deviations {
		if deviation.StartIndex <= spike && spike <= deviation.EndIndex {
			t.Fatalf("isolated raw GPS spike counted as a deviation: %+v", deviation)
		}
	}
}
