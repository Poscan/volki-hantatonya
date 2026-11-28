package osm

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"surgut-transit/pkg/geo"
)

func TestTurnRestrictionsQueryAndCache(t *testing.T) {
	q := Query(Config{BBox: geo.BBox{South: 61, North: 62, West: 73, East: 74}})
	if !strings.Contains(q, `rel[type=restriction]`) {
		t.Fatalf("restriction relations not requested: %s", q)
	}
	data, err := parse([]byte(`{"elements":[
		{"type":"node","id":1,"lat":61.25,"lon":73.39},
		{"type":"node","id":2,"lat":61.26,"lon":73.39},
		{"type":"way","id":11,"nodes":[1,2],"tags":{"highway":"primary"}},
		{"type":"relation","id":99,"tags":{"type":"restriction","restriction:bus":"only_right_turn"},"members":[
			{"type":"way","role":"from","ref":11},{"type":"node","role":"via","ref":2},{"type":"way","role":"to","ref":12}]},
		{"type":"relation","id":100,"tags":{"type":"restriction","restriction":"no_right_turn"},"members":[
			{"type":"way","role":"from","ref":11},{"type":"way","role":"via","ref":12},
			{"type":"way","role":"via","ref":13},{"type":"way","role":"to","ref":14}]}
	]}`))
	if err != nil {
		t.Fatal(err)
	}
	check := func(data *Data) {
		t.Helper()
		if !data.TurnRestrictionsLoaded || len(data.TurnRestrictions) != 2 || data.TurnRestrictions[0].ViaNode != 2 ||
			data.TurnRestrictions[0].Tags["restriction:bus"] != "only_right_turn" ||
			len(data.TurnRestrictions[1].ViaWays) != 2 || data.TurnRestrictions[1].ViaWays[1] != 13 {
			t.Fatalf("unexpected decoded restrictions: %+v", data.TurnRestrictions)
		}
	}
	check(data)
	path := filepath.Join(t.TempDir(), "roads.bin")
	if err = WriteCache(path, data); err != nil {
		t.Fatal(err)
	}
	cached, err := ReadCache(path)
	if err != nil {
		t.Fatal(err)
	}
	check(cached)
}

func TestLoadUpgradesLegacySnapshotOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "road-cache.bin")
	old := &Data{
		Timestamp:            "legacy",
		Nodes:                map[int64]Node{1: {ID: 1, Lat: 61.25, Lon: 73.39}, 2: {ID: 2, Lat: 61.26, Lon: 73.39}},
		Ways:                 []Way{{ID: 11, Nodes: []int64{1, 2}, Tags: map[string]string{"highway": "primary"}}},
		TrafficSignalsLoaded: true,
	}
	if err := WriteCache(path, old); err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.ParseForm() != nil || !strings.Contains(r.Form.Get("data"), "restriction") {
			http.Error(w, "missing restrictions", http.StatusBadRequest)
			return
		}
		fmt.Fprint(w, `{"osm3s":{"timestamp_osm_base":"current"},"elements":[
			{"type":"node","id":1,"lat":61.25,"lon":73.39},
			{"type":"node","id":2,"lat":61.26,"lon":73.39},
			{"type":"way","id":11,"nodes":[1,2],"tags":{"highway":"primary"}},
			{"type":"relation","id":99,"tags":{"type":"restriction","restriction":"no_u_turn"},"members":[
				{"type":"way","role":"from","ref":11},{"type":"node","role":"via","ref":2},{"type":"way","role":"to","ref":11}]}
		]}`)
	}))
	defer server.Close()
	config := Config{
		CachePath: path, BBox: geo.BBox{South: 61, North: 62, West: 73, East: 74},
		OverpassURLs: []string{server.URL}, Timeout: time.Second,
	}
	log := zerolog.Nop()
	for range 2 {
		data, err := Load(t.Context(), config, &log)
		if err != nil {
			t.Fatal(err)
		}
		if !data.TurnRestrictionsLoaded || data.Timestamp != "current" || len(data.TurnRestrictions) != 1 {
			t.Fatalf("cache not upgraded: %+v", data)
		}
	}
	if requests.Load() != 1 {
		t.Fatalf("refresh requests = %d, want 1", requests.Load())
	}
}

func TestOverpassCompactGETAndPOSTFallback(t *testing.T) {
	for _, test := range []struct {
		name      string
		query     string
		refuseGET bool
		methods   string
	}{
		{"compact", "rel[type=restriction];out body;", false, "GET"},
		{"long", strings.Repeat("abc", 700), false, "POST"},
		{"GET not accepted", "rel[type=restriction];out body;", true, "GET,POST"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var methods []string
			var lock sync.Mutex
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				lock.Lock()
				methods = append(methods, r.Method)
				lock.Unlock()
				if r.ParseForm() != nil || r.Form.Get("data") != test.query {
					http.Error(w, "unexpected query", http.StatusBadRequest)
					return
				}
				if test.refuseGET && r.Method == http.MethodGet {
					http.Error(w, "URI Too Long", http.StatusRequestURITooLong)
					return
				}
				fmt.Fprint(w, "ok")
			}))
			defer server.Close()
			result, err := queryOverpass(t.Context(), server.Client(), server.URL, test.query)
			lock.Lock()
			defer lock.Unlock()
			if err != nil || string(result) != "ok" || strings.Join(methods, ",") != test.methods {
				t.Fatalf("response %q, methods %v, err %v", result, methods, err)
			}
		})
	}
}
