package http

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"github.com/rs/zerolog"

	"surgut-transit/internal/model"
	"surgut-transit/internal/repository/runhistory"
	"surgut-transit/internal/service/assessment"
	"surgut-transit/pkg/geo"
)

type acceptanceRoutes struct {
	route *model.Route
}

func (r acceptanceRoutes) FindAll() []*model.Route { return []*model.Route{r.route} }
func (r acceptanceRoutes) FindByID(id string) *model.Route {
	if r.route.ID == id {
		return r.route
	}
	return nil
}

func TestStreamAcceptance(t *testing.T) {
	t.Parallel()
	line := geo.NewPolyline([]geo.Point{
		{Lat: 61.25, Lon: 73.35}, {Lat: 61.25, Lon: 73.37},
		{Lat: 61.26, Lon: 73.37}, {Lat: 61.26, Lon: 73.35},
		{Lat: 61.25, Lon: 73.35},
	})
	store, err := runhistory.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	log := zerolog.Nop()
	mux := runtime.NewServeMux()
	demo := NewDemo(acceptanceRoutes{route: &model.Route{ID: "42", Number: "42", Line: line}}, store, &log, nil)
	if err := demo.RegisterGateway(context.Background(), mux, "", nil); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(mux)
	defer server.Close()
	checkAcceptanceStream(t, server.URL+"/api/v1/demo/trips/stream?speed=1000", 3, false)
}

func TestFleetStreamAcceptance(t *testing.T) {
	t.Parallel()
	url := os.Getenv("FLEET_ACCEPTANCE_STREAM_URL")
	if url == "" {
		t.Skip("set FLEET_ACCEPTANCE_STREAM_URL to the integrated 100-trip SSE endpoint")
	}
	checkAcceptanceStream(t, url, 100, true)
}

func checkAcceptanceStream(t *testing.T, url string, wantTrips int, wantDetour bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("expected SSE, got status %s and content type %q", res.Status, res.Header.Get("Content-Type"))
	}

	plans := make(map[string]struct{})
	completed := make(map[string]struct{})
	matches := make(map[string]int)
	done := false
	scanner := bufio.NewScanner(res.Body)
	scanner.Buffer(make([]byte, 64*1024), 32*1024*1024)
	for scanner.Scan() {
		data, ok := strings.CutPrefix(scanner.Text(), "data: ")
		if !ok {
			continue
		}
		if done {
			t.Fatal("received another frame after done")
		}
		var frame assessment.LiveFrame
		if err := json.Unmarshal([]byte(data), &frame); err != nil {
			t.Fatal(err)
		}
		for _, plan := range frame.Plans {
			if _, exists := plans[plan.ID]; exists || plan.ID == "" {
				t.Fatalf("duplicate or empty plan ID %q", plan.ID)
			}
			plans[plan.ID] = struct{}{}
		}
		for _, update := range frame.Updates {
			if _, exists := plans[update.ID]; !exists {
				t.Fatalf("unknown trip %q", update.ID)
			}
			if _, exists := completed[update.ID]; exists {
				t.Fatalf("received another update for completed trip %q", update.ID)
			}
			if update.Status != "completed" {
				if update.Comparison != nil || len(update.Injected) != 0 {
					t.Fatalf("premature comparison or labels for %s", update.ID)
				}
				continue
			}
			completed[update.ID] = struct{}{}
			comparison := update.Comparison
			if comparison == nil || len(comparison.Missed) != 0 || len(comparison.FalsePositives) != 0 {
				t.Errorf("unexpected comparison for %s: %+v", update.ID, comparison)
				continue
			}
			scoredLabels := 0
			for _, label := range update.Injected {
				if acceptanceKind(label.Kind) {
					scoredLabels++
				}
			}
			detections := len(update.Report.Deviations)
			for _, stop := range update.Report.Stops {
				switch stop.Status {
				case "early", "late", "missed":
					detections++
				}
			}
			if len(comparison.Matches) != scoredLabels || len(comparison.Matches) != detections {
				t.Errorf("trip %s: %d pairs, %d scoreable labels and %d detections",
					update.ID, len(comparison.Matches), scoredLabels, detections)
			}
			for _, match := range comparison.Matches {
				if match.Detected.TripID != update.ID || match.Label.TripID != update.ID ||
					match.Detected.Kind != match.Label.Kind || !acceptanceKind(match.Label.Kind) {
					t.Errorf("unexpected match for %s: %+v", update.ID, match)
				}
				matches[match.Label.Kind]++
			}
		}
		done = frame.Done
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if !done || len(plans) != wantTrips || len(completed) != wantTrips {
		t.Fatalf("done=%v, plans=%d, completed=%d, expected %d trips", done, len(plans), len(completed), wantTrips)
	}
	if (matches["deviation"] > 0) != wantDetour || matches[assessment.LateArrivalKind]+matches[assessment.EarlyArrivalKind]+matches[assessment.MissedStopKind] == 0 {
		t.Fatalf("unexpected matches %v (detour expected: %t)", matches, wantDetour)
	}
}

func acceptanceKind(kind string) bool {
	switch kind {
	case "deviation", assessment.EarlyArrivalKind, assessment.LateArrivalKind, assessment.MissedStopKind:
		return true
	default:
		return false
	}
}
