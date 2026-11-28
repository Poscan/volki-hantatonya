package http

import (
	"bufio"
	"bytes"
	"encoding/csv"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"surgut-transit/internal/model"
	"surgut-transit/internal/repository/memory"
	"surgut-transit/internal/repository/runhistory"
	"surgut-transit/internal/service/assessment"
	"surgut-transit/pkg/geo"
	"surgut-transit/pkg/grpc/gateway"
	"surgut-transit/pkg/grpc/server"
)

func TestRunExportsThroughGateway(t *testing.T) {
	const runsPath = "/api/v1/demo/runs"
	const streamPath = "/api/v1/demo/trips/stream"
	routeRepo := memory.NewRouteRepository()
	line := geo.NewPolyline([]geo.Point{
		{Lat: 61.25, Lon: 73.35}, {Lat: 61.25, Lon: 73.37},
		{Lat: 61.26, Lon: 73.37}, {Lat: 61.26, Lon: 73.35}, {Lat: 61.25, Lon: 73.35},
	})
	route := &model.Route{ID: "route-42", Number: "42", Line: line}
	routeRepo.Save(route)

	dir := t.TempDir()
	startServer := func() *httptest.Server {
		t.Helper()
		store, err := runhistory.Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		log := zerolog.Nop()
		mux := server.NewGatewayMux()
		handler := gateway.NewPrefixGateway("/api", NewDemo(routeRepo, store, &log))
		if err := handler.RegisterGateway(t.Context(), mux, "", nil); err != nil {
			t.Fatal(err)
		}
		srv := httptest.NewServer(mux)
		t.Cleanup(srv.Close)
		return srv
	}

	srv := startServer()
	client := &http.Client{Timeout: 10 * time.Second}
	aborted := openRunStream(t, client, srv.URL+streamPath+"?speed=1")
	first := scanRunFrame(t, bufio.NewScanner(aborted))
	if first.RunID == "" || first.Done {
		t.Fatalf("unexpected first frame: %+v", first)
	}
	if err := aborted.Close(); err != nil {
		t.Fatal(err)
	}
	runResponse(t, client, srv.URL+runsPath+"/"+first.RunID, http.StatusNotFound)

	completed := make(chan string, 2)
	t.Run("parallel streams", func(t *testing.T) {
		for _, speed := range []string{"800", "1000"} {
			t.Run(speed, func(t *testing.T) {
				t.Parallel()
				body := openRunStream(t, client, srv.URL+streamPath+"?speed="+speed)
				defer body.Close()
				scanner := bufio.NewScanner(body)
				frame := scanRunFrame(t, scanner)
				id := frame.RunID
				plans := frame.Plans
				samples := make(map[string][]assessment.Sample)
				final := make(map[string]assessment.TripUpdate)
				for {
					if id == "" || frame.RunID != id {
						t.Fatalf("run ID changed from %q to %q", id, frame.RunID)
					}
					for _, update := range frame.Updates {
						samples[update.ID] = append(samples[update.ID], update.Samples...)
						if update.Status == "completed" {
							final[update.ID] = update
						}
					}
					if frame.Done {
						break
					}
					frame = scanRunFrame(t, scanner)
				}
				if len(plans) != 3 || len(final) != 3 {
					t.Fatalf("plans=%d finished trips=%d", len(plans), len(final))
				}

				path := srv.URL + runsPath + "/" + id
				result, _ := runResponse(t, client, path, http.StatusOK)
				var run assessment.Run
				if err := json.Unmarshal(result, &run); err != nil {
					t.Fatal(err)
				}
				if run.ID != id || run.TripCount != 3 || len(run.Trips) != 3 ||
					!run.SimulationStartedAt.Equal(liveStart) || !run.SimulationFinishedAt.Equal(frame.At) || run.CompletedAt.IsZero() {
					t.Fatalf("unexpected run summary: %+v", run.RunSummary)
				}
				for i, trip := range run.Trips {
					plan := plans[i]
					last := final[plan.ID]
					if !reflect.DeepEqual(trip.Plan, plan) ||
						len(trip.Samples) == 0 || !reflect.DeepEqual(trip.Samples, samples[plan.ID]) ||
						!reflect.DeepEqual(trip.Report, last.Report) || !reflect.DeepEqual(trip.Comparison, last.Comparison) ||
						!reflect.DeepEqual(trip.Injected, append([]assessment.Event{}, last.Injected...)) {
						t.Fatalf("archived trip %q differs from stream", plan.ID)
					}
				}

				got, header := runResponse(t, client, path+"/export?format=json", http.StatusOK)
				if !bytes.Equal(result, got) || header.Get("Content-Disposition") != "attachment; filename=\"run-"+id+".json\"" {
					t.Fatal("exported JSON differs from run response or has wrong filename")
				}
				got, header = runResponse(t, client, path+"/export?format=csv", http.StatusOK)
				if header.Get("Content-Disposition") != "attachment; filename=\"run-"+id+".csv\"" ||
					header.Get("Content-Type") != "text/csv; charset=utf-8" {
					t.Fatalf("unexpected CSV headers: %v", header)
				}
				checkRunCSV(t, got, run)
				completed <- id
			})
		}
	})
	close(completed)
	want := map[string]bool{}
	for id := range completed {
		want[id] = true
	}
	if len(want) != 2 || want[first.RunID] {
		t.Fatalf("expected two distinct completed runs, got %v", want)
	}

	srv.Close()
	srv = startServer()
	result, _ := runResponse(t, client, srv.URL+runsPath, http.StatusOK)
	var history struct {
		Runs []assessment.RunSummary `json:"runs"`
	}
	if err := json.Unmarshal(result, &history); err != nil {
		t.Fatal(err)
	}
	if len(history.Runs) != 2 || !history.Runs[0].CompletedAt.After(history.Runs[1].CompletedAt) {
		t.Fatalf("unexpected history order: %+v", history.Runs)
	}
	for _, summary := range history.Runs {
		if !want[summary.ID] || summary.TripCount != 3 {
			t.Fatalf("unexpected history entry: %+v", summary)
		}
		delete(want, summary.ID)
		runResponse(t, client, srv.URL+runsPath+"/"+summary.ID, http.StatusOK)
	}
	runResponse(t, client, srv.URL+runsPath+"/"+first.RunID, http.StatusNotFound)
	runResponse(t, client, srv.URL+runsPath+"/"+history.Runs[0].ID+"/export?format=other", http.StatusBadRequest)
	result, _ = runResponse(t, client, srv.URL+"/api/v1/demo/trip?route_id="+route.ID, http.StatusOK)
	var single assessment.Trip
	if err := json.Unmarshal(result, &single); err != nil || single.RouteID != route.ID || len(single.Telemetry) == 0 {
		t.Fatalf("single trip export failed: %v", err)
	}
}

func checkRunCSV(t *testing.T, data []byte, run assessment.Run) {
	t.Helper()
	rows, err := csv.NewReader(bytes.NewReader(data)).ReadAll()
	if err != nil || len(rows) != 4 || len(rows[0]) != 24 {
		t.Fatalf("CSV: rows=%d err=%v", len(rows), err)
	}
	const header = "run_id,simulation_started_at,simulation_finished_at,completed_at,trip_count,trip_id,vehicle_id,route_id,route_number,scenario,planned_at,passed,sample_count,stop_count,visited_count,deviation_count,match_count,missed_count,false_positive_count,plan_json,samples_json,report_json,injected_json,comparison_json"
	if !strings.HasPrefix(string(data), header+"\r\n") {
		t.Fatalf("unexpected CSV header: %q", rows[0])
	}
	for i, row := range rows[1:] {
		trip := run.Trips[i]
		if row[0] != run.ID || row[5] != trip.Plan.ID || row[9] != trip.Plan.Scenario ||
			row[11] != strconv.FormatBool(trip.Report.Passed) || row[12] != strconv.Itoa(len(trip.Samples)) {
			t.Fatalf("unexpected summary in row %d", i)
		}
		for j, value := range []any{trip.Plan, trip.Samples, trip.Report, trip.Injected, trip.Comparison} {
			want, err := json.Marshal(value)
			if err != nil || row[19+j] != string(want) {
				t.Fatalf("unexpected %s in row %d: %v", rows[0][19+j], i, err)
			}
		}
	}
}

func openRunStream(t *testing.T, client *http.Client, url string) io.ReadCloser {
	t.Helper()
	resp, err := client.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		t.Fatalf("GET %s: %s", url, resp.Status)
	}
	return resp.Body
}

func scanRunFrame(t *testing.T, scanner *bufio.Scanner) assessment.LiveFrame {
	t.Helper()
	for scanner.Scan() {
		if data, found := strings.CutPrefix(scanner.Text(), "data: "); found {
			var frame assessment.LiveFrame
			if err := json.Unmarshal([]byte(data), &frame); err != nil {
				t.Fatal(err)
			}
			return frame
		}
	}
	t.Fatalf("stream ended before done: %v", scanner.Err())
	return assessment.LiveFrame{}
}

func runResponse(t *testing.T, client *http.Client, url string, status int) ([]byte, http.Header) {
	t.Helper()
	resp, err := client.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != status {
		t.Fatalf("GET %s: status=%s expected=%d error=%v body=%s", url, resp.Status, status, err, body)
	}
	return body, resp.Header
}
