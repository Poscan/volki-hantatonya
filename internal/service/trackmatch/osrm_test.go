package trackmatch

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"surgut-transit/internal/service/assessment"
	"surgut-transit/pkg/geo"
)

func samplesAt(seconds ...int64) []assessment.Sample {
	result := make([]assessment.Sample, 0, len(seconds))
	for i, second := range seconds {
		result = append(result, assessment.Sample{
			At: time.Unix(second, 0), Position: geo.Point{Lat: 61.25, Lon: 73.35 + float64(i)/10000},
			SpeedKMH: 30, Bearing: 90,
		})
	}
	return result
}

func newTestClient(t *testing.T, maxPoints int, handler http.HandlerFunc) *Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client, err := New(Config{URL: server.URL + "/osrm/", MaxPoints: maxPoints})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func respond(w http.ResponseWriter, routes ...[]coordinate) {
	var tracepoints []any
	var matchings []any
	for i, route := range routes {
		var geometry []coordinate
		for j, point := range route {
			if point == nil {
				tracepoints = append(tracepoints, nil)
				continue
			}
			tracepoints = append(tracepoints, map[string]any{"location": point, "matchings_index": i, "waypoint_index": j})
			geometry = append(geometry, point)
		}
		matchings = append(matchings, map[string]any{
			"geometry": map[string]any{"type": "LineString", "coordinates": geometry}, "confidence": 0.8,
		})
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"code": "Ok", "matchings": matchings, "tracepoints": tracepoints})
}

func TestMatchChunksGapsAndUnmatchedPoints(t *testing.T) {
	raw := samplesAt(100, 105, 110, 115, 120, 150, 155, 160, 160, 165, 170, 200)
	raw[2].Position.Lat += 0.2 // Outlier survives in the input and becomes a null tracepoint.
	original := append([]assessment.Sample(nil), raw...)

	var call atomic.Int32
	client := newTestClient(t, 4, func(w http.ResponseWriter, r *http.Request) {
		i := int(call.Add(1) - 1)
		wantTimes := []string{"100;105;110;115", "115;120", "150;155;160", "160;165;170"}
		if i >= len(wantTimes) {
			t.Errorf("unexpected extra request")
			return
		}
		q := r.URL.Query()
		if r.Method != http.MethodGet || !strings.HasPrefix(r.URL.Path, "/osrm/match/v1/driving/73.") ||
			q.Get("timestamps") != wantTimes[i] || q.Get("overview") != "full" ||
			q.Get("geometries") != "geojson" || q.Get("gaps") != "split" ||
			q.Get("radiuses") != strings.TrimSuffix(strings.Repeat("15;", strings.Count(wantTimes[i], ";")+1), ";") {
			t.Errorf("unexpected request %d: %s", i, r.URL)
		}
		p := func(n int) coordinate { return coordinate{73.35 + float64(n)/10000, 61.25} }
		switch i {
		case 0:
			respond(w, []coordinate{p(0), p(1), nil, p(3)})
		case 1:
			respond(w, []coordinate{p(3), p(4)})
		case 2:
			w.WriteHeader(http.StatusBadRequest)
			_, _ = fmt.Fprint(w, `{"code":"NoMatch"}`)
		case 3:
			respond(w, []coordinate{p(8), p(9), p(10)})
		}
	})
	result, err := client.Match(t.Context(), raw)
	if err != nil || result.Status != "partial" || result.Matched != 7 || result.Total != len(raw) || call.Load() != 4 {
		t.Fatalf("result=%+v calls=%d err=%v", result, call.Load(), err)
	}
	if !reflect.DeepEqual(original, raw) || len(result.Tracepoints) != len(raw) {
		t.Fatal("raw indexing or samples changed")
	}
	for i, point := range result.Tracepoints {
		want := i != 2 && i != 5 && i != 6 && i != 7 && i != 11
		if (point != nil) != want || (want && geo.Distance(*point, raw[i].Position) > 0.01) {
			t.Errorf("tracepoint %d=%+v want match=%v", i, point, want)
		}
	}
	var ranges [][2]int
	for _, segment := range result.Segments {
		ranges = append(ranges, [2]int{segment.FromIndex, segment.ToIndex})
	}
	if !reflect.DeepEqual(ranges, [][2]int{{0, 3}, {3, 4}, {8, 10}}) {
		t.Fatalf("unexpected geometry ranges: %v", ranges)
	}
}

func TestMatchSeparateOSRMGeometriesAndFailure(t *testing.T) {
	raw := samplesAt(100, 105, 110, 115, 120, 125, 130)
	var calls atomic.Int32
	c := newTestClient(t, 5, func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			respond(w, []coordinate{{73.35, 61.25}, {73.3501, 61.25}, nil}, []coordinate{{73.3503, 61.25}, {73.3504, 61.25}})
			return
		}
		http.Error(w, "down", http.StatusServiceUnavailable)
	})
	result, err := c.Match(t.Context(), raw)
	if err == nil || result.Status != "partial" || result.Matched != 4 || len(result.Segments) != 2 ||
		result.Segments[0].ToIndex != 1 || result.Segments[1].FromIndex != 3 || result.Tracepoints[6] != nil {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	result, err = c.Match(t.Context(), raw)
	if err == nil || result.Status != "unavailable" || len(result.Segments) != 0 || result.Matched != 0 {
		t.Fatalf("result=%+v err=%v", result, err)
	}
}

func TestMatchDoesNotChangeDetectorInput(t *testing.T) {
	planAt := func(i int) geo.Point { return geo.Point{Lat: 61.25, Lon: 73.35 + float64(i)/1000} }
	plan := geo.NewPolyline([]geo.Point{planAt(0), planAt(8)})
	for _, tc := range []struct {
		name              string
		rawLat            float64
		matchedLat        float64
		rawDeviations     int
		snappedDeviations int
	}{
		{"above-threshold GPS bias removed", 61.2512, 61.25, 1, 0},
		{"parallel-road deviation retained", 61.2512, 61.2512, 1, 1},
		{"wrong road could mask genuine deviation", 61.2512, 61.25, 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := samplesAt(100, 105, 110, 115, 120, 125, 130, 135, 140)
			raw[0].SpeedKMH = 0
			var coords []coordinate
			for i := range raw {
				raw[i].Position = planAt(i)
				lat := planAt(i).Lat
				if i >= 2 && i <= 6 {
					raw[i].Position.Lat = tc.rawLat
					lat = tc.matchedLat
				}
				coords = append(coords, coordinate{planAt(i).Lon, lat})
			}
			checkpoints := []assessment.Checkpoint{{Name: "Старт", Planned: raw[0].At, Position: planAt(0)}}
			analyze := func(samples []assessment.Sample) assessment.Report {
				return assessment.Analyze(plan, nil, checkpoints, samples, assessment.DemoThresholdM)
			}
			rawBefore := analyze(raw)
			c := newTestClient(t, 0, func(w http.ResponseWriter, _ *http.Request) { respond(w, coords) })
			result, err := c.Match(t.Context(), raw)
			if err != nil || result.Matched != len(raw) {
				t.Fatalf("result=%+v err=%v", result, err)
			}
			matched := append([]assessment.Sample(nil), raw...)
			for i, point := range result.Tracepoints {
				matched[i].Position = *point
			}
			candidate, rawAfter := analyze(matched), analyze(raw)
			if len(rawBefore.Deviations) != tc.rawDeviations || len(candidate.Deviations) != tc.snappedDeviations ||
				rawBefore.Passed != (tc.rawDeviations == 0) || candidate.Passed != (tc.snappedDeviations == 0) ||
				!reflect.DeepEqual(rawBefore, rawAfter) {
				t.Fatalf("raw deviations=%d, candidate deviations=%d, raw verdict=%v, candidate verdict=%v",
					len(rawBefore.Deviations), len(candidate.Deviations), rawBefore.Passed, candidate.Passed)
			}
			t.Logf("raw deviations=%d, candidate deviations=%d, raw verdict=%v, candidate verdict=%v",
				len(rawBefore.Deviations), len(candidate.Deviations), rawBefore.Passed, candidate.Passed)
		})
	}
}

func TestMatchLongTraceUsesBoundedRequests(t *testing.T) {
	const count = 501
	times := make([]int64, count)
	for i := range times {
		times[i] = 100 + int64(5*i)
	}
	raw := samplesAt(times...)
	var calls atomic.Int32
	c := newTestClient(t, 0, func(w http.ResponseWriter, r *http.Request) {
		timestamps := strings.Split(r.URL.Query().Get("timestamps"), ";")
		i := int(calls.Add(1) - 1)
		if len(timestamps) > 100 || timestamps[0] != strconv.FormatInt(times[i*99], 10) {
			t.Errorf("incorrect chunk %d: len=%d start=%s", i, len(timestamps), timestamps[0])
		}
		points := make([]coordinate, len(timestamps))
		for j := range points {
			points[j] = coordinate{raw[i*99+j].Position.Lon, raw[i*99+j].Position.Lat}
		}
		respond(w, points)
	})
	result, err := c.Match(t.Context(), raw)
	if err != nil || result.Matched != count || len(result.Segments) != 6 || calls.Load() != 6 || result.Status != "matched" {
		t.Fatalf("status=%s count=%d segments=%d calls=%d err=%v", result.Status, result.Matched, len(result.Segments), calls.Load(), err)
	}
}

func TestMatchUpstreamTimeout(t *testing.T) {
	c := newTestClient(t, 0, func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	})
	c.httpClient.Timeout = 30 * time.Millisecond
	result, err := c.Match(t.Context(), samplesAt(100, 105))
	if err == nil || result.Status != "unavailable" || result.Matched != 0 || strings.Contains(err.Error(), "73.35") {
		t.Fatalf("result=%+v err=%v", result, err)
	}
}
