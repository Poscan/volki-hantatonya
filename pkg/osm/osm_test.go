package osm

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rs/zerolog"

	"surgut-transit/pkg/geo"
)

const sample = `{"osm3s":{"timestamp_osm_base":"2026-11-01T00:00:00Z"},"elements":[
{"type":"node","id":1,"lat":61.25,"lon":73.30,"tags":{"highway":"traffic_signals"}},
{"type":"node","id":2,"lat":61.25,"lon":73.31},
{"type":"node","id":3,"lat":61.2501,"lon":73.305,"tags":{"highway":"bus_stop","name":"Сургутский госуниверситет"}},
{"type":"way","id":10,"nodes":[1,2],"tags":{"highway":"primary","name":"проспект Ленина","access":"private","bus":"yes","oneway":"yes","oneway:bus":"no"}},
{"type":"relation","id":100,"tags":{"type":"route","route":"bus","ref":"10","from":"п. Финский","to":"Университет"},"members":[
 {"type":"way","ref":10,"role":"","geometry":[{"lat":61.25,"lon":73.30},null,{"lat":61.25,"lon":73.31}]},
 {"type":"node","ref":3,"role":"platform"}]}]}`

func TestLoadFromCacheWithoutNetwork(t *testing.T) {
	path := filepath.Join(t.TempDir(), "roads.osm.bin")
	parsed, err := parse([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	if err := WriteCache(path, parsed); err != nil {
		t.Fatal(err)
	}
	logger := zerolog.Nop()
	cfg := Config{BBox: geo.BBox{South: 61, West: 73, North: 62, East: 74}, CachePath: path}

	data, err := Load(context.Background(), cfg, &logger)
	if err != nil {
		t.Fatal(err)
	}
	if len(data.Routes) != 1 || data.Routes[0].Ref != "10" || len(data.Routes[0].Ways) != 1 || len(data.Routes[0].Ways[0]) != 2 {
		t.Fatalf("routes: %+v", data.Routes)
	}
	if len(data.Stops) != 1 || data.Stops[0].Name != "Сургутский госуниверситет" || data.Stops[0].Kind != StopPlatform {
		t.Fatalf("stops: %+v", data.Stops)
	}
	if len(data.Nodes) != 3 || len(data.Ways) != 1 || data.Ways[0].Tags["name"] != "проспект Ленина" {
		t.Fatalf("unexpected data: %+v", data)
	}
	for key, want := range map[string]string{"access": "private", "bus": "yes", "oneway": "yes", "oneway:bus": "no"} {
		if got := data.Ways[0].Tags[key]; got != want {
			t.Errorf("cached way tag %s = %q, want %q", key, got, want)
		}
	}
	if !data.TrafficSignalsLoaded || len(data.TrafficSignals) != 1 || data.TrafficSignals[0].ID != 1 {
		t.Fatalf("traffic signals: %+v", data.TrafficSignals)
	}
	if data.Timestamp != "2026-11-01T00:00:00Z" || !strings.HasPrefix(data.Source, "cache:") {
		t.Fatalf("timestamp=%q source=%q", data.Timestamp, data.Source)
	}
}

func TestQuery(t *testing.T) {
	q := Query(Config{BBox: geo.BBox{South: 61.2, West: 73.3, North: 61.3, East: 73.5}})
	for _, want := range []string{"[out:json]", "(61.200000,73.300000,61.300000,73.500000)", "residential", "service", "busway", "(._;>;)", "out body;", `node["highway"="bus_stop"]`, `node["highway"="traffic_signals"]`, `rel["type"="route"]["route"="bus"]`, "out geom("} {
		if !strings.Contains(q, want) {
			t.Errorf("query has no %q:\n%s", want, q)
		}
	}
	if strings.Contains(q, `["access"`) {
		t.Fatalf("query would pre-filter roads whose bus access can override general restrictions:\n%s", q)
	}
}

func TestMissingCacheAndNoEndpoints(t *testing.T) {
	logger := zerolog.Nop()
	cfg := Config{BBox: geo.BBox{South: 61, West: 73, North: 62, East: 74}, CachePath: filepath.Join(t.TempDir(), "none.osm.bin")}
	if _, err := Load(context.Background(), cfg, &logger); err == nil {
		t.Fatal("expected error")
	}
}

func TestBrokenCacheFallsBackToFetch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "roads.osm.bin")
	if err := os.WriteFile(path, []byte("garbage"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(sample))
	}))
	defer srv.Close()

	logger := zerolog.Nop()
	cfg := Config{BBox: geo.BBox{South: 61, West: 73, North: 62, East: 74}, CachePath: path, OverpassURLs: []string{srv.URL}}
	data, err := Load(context.Background(), cfg, &logger)
	if err != nil {
		t.Fatal(err)
	}
	if data.Source != srv.URL || len(data.Ways) != 1 {
		t.Fatalf("source=%q ways=%d", data.Source, len(data.Ways))
	}

	// второй запуск читает из файла, сервер больше не нужен
	srv.Close()
	data, err = Load(context.Background(), cfg, &logger)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(data.Source, "cache:") || len(data.Nodes) != 3 {
		t.Fatalf("source=%q nodes=%d", data.Source, len(data.Nodes))
	}
}

func TestFetchFallsBackToNextMirror(t *testing.T) {
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "too many requests", http.StatusTooManyRequests)
	}))
	defer bad.Close()
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(sample))
	}))
	defer good.Close()

	logger := zerolog.Nop()
	cfg := Config{BBox: geo.BBox{South: 61, West: 73, North: 62, East: 74}, OverpassURLs: []string{bad.URL, good.URL}}
	data, err := Load(context.Background(), cfg, &logger)
	if err != nil {
		t.Fatal(err)
	}
	if data.Source != good.URL {
		t.Fatalf("source=%q", data.Source)
	}
}

func TestFillTrafficSignalsInExistingRoadCache(t *testing.T) {
	path := filepath.Join(t.TempDir(), "roads.osm.bin")
	initial, err := parse([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	initial.TrafficSignalsLoaded, initial.TrafficSignals = false, nil
	if err := WriteCache(path, initial); err != nil {
		t.Fatal(err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if query := r.FormValue("data"); !strings.Contains(query, `node["highway"="traffic_signals"]`) ||
			strings.Contains(query, "way[") {
			http.Error(w, "expected a query only for traffic signals", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"elements":[{"type":"node","id":4,"lat":61.25,"lon":73.305,"tags":{"traffic_signals:direction":"backward"}}]}`))
	}))
	defer server.Close()
	cfg := Config{
		BBox: geo.BBox{South: 61, West: 73, North: 62, East: 74}, CachePath: path, OverpassURLs: []string{server.URL},
	}
	logger := zerolog.Nop()
	data, err := Load(t.Context(), cfg, &logger)
	if err != nil {
		t.Fatal(err)
	}
	if len(data.Ways) != len(initial.Ways) || len(data.Routes) != len(initial.Routes) ||
		!data.TrafficSignalsLoaded || len(data.TrafficSignals) != 1 || data.TrafficSignals[0].ID != 4 {
		t.Fatalf("unexpected data: %+v", data)
	}

	cfg.OverpassURLs = nil
	cached, err := Load(t.Context(), cfg, &logger)
	if err != nil || !cached.TrafficSignalsLoaded || len(cached.TrafficSignals) != 1 || cached.TrafficSignals[0].ID != 4 ||
		cached.TrafficSignals[0].SignalDirection != "backward" {
		t.Fatalf("signal layer missing in offline cache: %+v, %v", cached, err)
	}
}
