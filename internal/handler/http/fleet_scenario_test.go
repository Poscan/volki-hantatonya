package http

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"surgut-transit/internal/model"
	"surgut-transit/internal/repository/runhistory"
	"surgut-transit/internal/service/assessment"
	"surgut-transit/pkg/geo"
	"surgut-transit/pkg/grpc/gateway"
	"surgut-transit/pkg/grpc/server"
)

func TestConfiguredFleetThroughGateway(t *testing.T) {
	t.Parallel()
	const stream = "/api/v1/demo/trips/stream"
	const runs = "/api/v1/demo/runs"
	line := geo.NewPolyline([]geo.Point{
		{Lat: 61.25, Lon: 73.35}, {Lat: 61.25, Lon: 73.37},
		{Lat: 61.26, Lon: 73.37}, {Lat: 61.26, Lon: 73.35}, {Lat: 61.25, Lon: 73.35},
	})
	store, err := runhistory.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	log := zerolog.Nop()
	mux := server.NewGatewayMux()
	demo := NewDemo(acceptanceRoutes{route: &model.Route{ID: "42", Number: "42", Line: line}}, store, &log, nil)
	if err := gateway.NewPrefixGateway("/api", demo).RegisterGateway(t.Context(), mux, "", nil); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(mux)
	defer srv.Close()
	client := &http.Client{Timeout: 10 * time.Second}
	post := func(body string) *http.Response {
		t.Helper()
		resp, err := client.Post(srv.URL+stream, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	for _, test := range []struct {
		name   string
		body   string
		status int
		detail string
	}{
		{"null body", `null`, 400, "JSON"},
		{"invalid traffic signals", `{"trafficSignals":"true"}`, 400, "JSON"},
		{"unknown rule", `{"rules":{"lateSecondz":90}}`, 400, "JSON"},
		{"invalid time", `{"events":[{"trips":[2],"kind":"gps_spike","atSeconds":1}]}`, 400, "кратны"},
		{"window past finish", `{"events":[{"trips":[2],"kind":"gps_gap","durationSeconds":86400}]}`, 400, "выходит за план"},
		{"overlap", `{"events":[{"trips":[2],"kind":"traffic","durationSeconds":20},{"trips":[2],"kind":"delay","atSeconds":5,"durationSeconds":10}]}`, 400, "перекрываются"},
		{"bad trip", `{"events":[{"trips":[4],"kind":"gps_spike"}]}`, 400, "диапазона"},
		{"duplicate trip", `{"events":[{"trips":[2,2],"kind":"gps_spike"}]}`, 400, "повторно"},
		{"missing trips", `{"events":[{"kind":"gps_spike"}]}`, 400, "trips"},
		{"invalid rule", `{"rules":{"minStopFraction":1.1}}`, 400, "правила зачёта"},
		{"impossible detour", `{"events":[{"trips":[2],"kind":"deviation","durationSeconds":30}]}`, 422, "рейс 2"},
	} {
		t.Run(test.name, func(t *testing.T) {
			resp := post(test.body)
			defer resp.Body.Close()
			body, err := io.ReadAll(resp.Body)
			if err != nil || resp.StatusCode != test.status || !strings.Contains(string(body), test.detail) ||
				strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
				t.Fatalf("status=%d type=%q body=%s error=%v", resp.StatusCode, resp.Header.Get("Content-Type"), body, err)
			}
		})
	}
	history, _ := runResponse(t, client, srv.URL+runs, http.StatusOK)
	if strings.TrimSpace(string(history)) != `{"runs":[]}` {
		t.Fatalf("invalid requests appeared in history: %s", history)
	}

	const settings = `"speed":1000,"routeIds":["42"],"seed":42,
		"departures":["2026-01-01T08:00:15+05:00","2026-01-01T08:00:00+05:00","2026-01-01T08:00:30+05:00"],
		"events":[
			{"trips":[1,3],"kind":"delay","durationSeconds":75},
			{"trips":[2],"kind":"gps_noise","durationSeconds":5,"intensity":1}
		]`
	finish := func(body string) assessment.Run {
		t.Helper()
		resp := post(body)
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "text/event-stream" {
			t.Fatalf("unexpected response: %s %v", resp.Status, resp.Header)
		}
		scanner := bufio.NewScanner(resp.Body)
		frame := scanRunFrame(t, scanner)
		plans := frame.Plans
		if len(plans) != 3 || !plans[1].PlannedAt.Before(plans[0].PlannedAt) {
			t.Fatalf("plans are out of request order: %+v", plans)
		}
		completed := make(map[string]assessment.TripUpdate)
		for {
			for _, update := range frame.Updates {
				if update.Status == "completed" {
					completed[update.ID] = update
				}
			}
			if frame.Done {
				break
			}
			frame = scanRunFrame(t, scanner)
		}
		if len(completed) != len(plans) {
			t.Fatalf("completed %d of %d trips", len(completed), len(plans))
		}
		runURL := srv.URL + runs + "/" + frame.RunID
		data, _ := runResponse(t, client, runURL, http.StatusOK)
		var run assessment.Run
		if err := json.Unmarshal(data, &run); err != nil {
			t.Fatal(err)
		}
		if len(run.Trips) != len(plans) || !run.SimulationStartedAt.Equal(plans[1].PlannedAt) {
			t.Fatalf("wrong trip count or start in archive: %+v", run.RunSummary)
		}
		for i, trip := range run.Trips {
			update := completed[plans[i].ID]
			if !reflect.DeepEqual(trip.Plan, plans[i]) || !reflect.DeepEqual(trip.Report, update.Report) ||
				!reflect.DeepEqual(trip.Injected, update.Injected) || !reflect.DeepEqual(trip.Comparison, update.Comparison) {
				t.Fatalf("archive differs from SSE for trip %d", i+1)
			}
		}
		export, _ := runResponse(t, client, runURL+"/export?format=json", http.StatusOK)
		if !bytes.Equal(data, export) {
			t.Fatal("JSON export differs from archived run")
		}
		export, _ = runResponse(t, client, runURL+"/export?format=csv", http.StatusOK)
		checkRunCSV(t, export, run)
		return run
	}

	custom := finish(`{` + settings + `,"rules":{"lateSeconds":90}}`)
	standard := finish(`{` + settings + `}`)
	noSignalData := finish(`{` + settings + `,"trafficSignals":true}`)
	for i, trip := range custom.Trips {
		control := standard.Trips[i]
		withSignals := noSignalData.Trips[i]
		if control.Report.SignalWait != nil || withSignals.Report.SignalWait == nil ||
			*withSignals.Report.SignalWait != (assessment.SignalWait{}) {
			t.Fatalf("trip %d: wrong signal reporting without map data", i+1)
		}
		withSignals.Report.SignalWait = nil
		if !reflect.DeepEqual(withSignals.Plan.Checkpoints, control.Plan.Checkpoints) ||
			!reflect.DeepEqual(withSignals.Report, control.Report) ||
			!reflect.DeepEqual(withSignals.Injected, control.Injected) ||
			!reflect.DeepEqual(withSignals.Samples, control.Samples) {
			t.Fatalf("trip %d: enabling signals without data changed the run", i+1)
		}
		if !trip.Report.Passed || trip.Report.LateSeconds != 90 || control.Report.LateSeconds != 60 ||
			!reflect.DeepEqual(trip.Injected, control.Injected) || !reflect.DeepEqual(trip.Samples, control.Samples) {
			t.Fatalf("rule change affected scenario or failed to apply for trip %d", i+1)
		}
		if i == 1 {
			if !control.Report.Passed || len(trip.Injected) != 1 || trip.Injected[0].Kind != assessment.EventGPSNoise {
				t.Fatalf("unexpected outcome for GPS-only trip: %+v", trip.Report)
			}
			continue
		}
		if control.Report.Passed || len(control.Comparison.Matches) != 3 || len(trip.Comparison.Missed) != 3 ||
			len(trip.Injected) != 4 || trip.Injected[0].Kind != assessment.EventDelay {
			t.Fatalf("trip %d: unexpected effect on verdict or comparison", i+1)
		}
	}
}
