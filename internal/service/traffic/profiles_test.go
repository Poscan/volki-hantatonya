package traffic

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"surgut-transit/internal/model"
	"surgut-transit/internal/roadnet"
	"surgut-transit/pkg/geo"
	"surgut-transit/pkg/osm"
)

func TestLoadSurgutProfiles(t *testing.T) {
	file, err := os.Open("../../../configs/traffic/surgut-profiles.json")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	catalog, err := LoadProfiles(file)
	if err != nil {
		t.Fatal(err)
	}
	if len(catalog.Profiles) != 37 || catalog.Fallback == nil {
		t.Fatalf("unexpected traffic catalog: %d profiles", len(catalog.Profiles))
	}
	for _, profile := range catalog.Profiles {
		for slot := range Slots {
			if profile.Weekday[slot].Factor <= 0 || profile.Weekend[slot].Factor <= 0 {
				t.Fatalf("missing interval %d for %s", slot, profile.ID)
			}
		}
	}
}

func TestLoadRejectsMissingAndDuplicateSlots(t *testing.T) {
	file, err := os.ReadFile("../../../configs/traffic/surgut-profiles.json")
	if err != nil {
		t.Fatal(err)
	}
	var original struct {
		Metadata json.RawMessage `json:"metadata"`
		Profiles []struct {
			ID   string                       `json:"profile_id"`
			Days map[string][]json.RawMessage `json:"days"`
		} `json:"profiles"`
	}
	if err := json.Unmarshal(file, &original); err != nil {
		t.Fatal(err)
	}
	original.Profiles = original.Profiles[:1]
	weekday := original.Profiles[0].Days["weekday"]
	for _, slots := range [][]json.RawMessage{weekday[1:], append(append([]json.RawMessage{}, weekday[1:]...), weekday[1])} {
		original.Profiles[0].Days["weekday"] = slots
		data, err := json.Marshal(original)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := LoadProfiles(bytes.NewReader(data)); err == nil {
			t.Fatal("accepted invalid slot coverage")
		}
	}
}

func TestScheduleInterpolationAndMidnight(t *testing.T) {
	p := Profile{SourceSlotMinutes: halfHour}
	p.Weekday[0] = Level{.90, .1}
	p.Weekday[32] = Level{.60, .5}
	p.Weekday[33] = Level{.70, .6}
	p.Weekday[34] = Level{.80, .7}
	p.Weekday[94] = Level{.80, .2}
	p.Weekend[0] = Level{1, .4}
	p.Weekend[32] = Level{.75, .9}
	p.Weekend[94] = Level{.70, .8}
	for _, test := range []struct {
		at   string
		want Level
	}{
		{"2026-11-27T03:00:00Z", Level{.60, .5}}, // Friday 08:00 in Surgut.
		{"2026-11-27T08:07:30+05:00", Level{.65, .55}},
		{"2026-11-27T08:15:00+05:00", Level{.70, .6}},
		{"2026-11-27T23:45:00+05:00", Level{.90, .3}},
		{"2026-11-28T00:00:00+05:00", Level{1, .4}},
		{"2026-11-28T08:00:00+05:00", Level{.75, .9}},
		{"2026-11-29T23:45:00+05:00", Level{.80, .45}},
		{"2026-11-30T00:00:00+05:00", Level{.90, .1}},
	} {
		at, err := time.Parse(time.RFC3339, test.at)
		if err != nil {
			t.Fatal(err)
		}
		got := At(at).Interpolate(&p)
		if math.Abs(got.Factor-test.want.Factor) > 1e-9 || math.Abs(got.Load-test.want.Load) > 1e-9 {
			t.Errorf("%s: got %+v, want %+v", test.at, got, test.want)
		}
	}
}

func TestLoadNativeQuarterHourKeepsEverySample(t *testing.T) {
	rows := make([]slot, 0, Slots)
	for index := range Slots {
		factor, load := .9-float64(index)/1000, float64(index)/100
		minutes := index * SlotMinutes
		rows = append(rows, slot{Index: &index, Time: fmt.Sprintf("%02d:%02d", minutes/60, minutes%60), Factor: &factor, Load: &load})
	}
	day, err := loadDay(rows, SlotMinutes)
	if err != nil {
		t.Fatal(err)
	}
	if day[33] != (Level{.9 - 33.0/1000, .33}) {
		t.Fatalf("quarter-hour measurement was changed: %+v", day[33])
	}
}

func TestHistoricalCorridorEstimatesVaryByRoadAndTime(t *testing.T) {
	file, err := os.Open("../../../configs/traffic/surgut-profiles.json")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	catalog, err := LoadProfiles(file)
	if err != nil {
		t.Fatal(err)
	}
	road := func(id int64, highway, name string) model.RoadEdge {
		return model.RoadEdge{ID: model.EdgeID{Way: id, From: 10, To: 20}, Highway: highway, Name: name}
	}
	confirmedRoad := road(9, "primary", "улица Энтузиастов")
	approved := catalog.Profiles["survey_001"]
	network := NewRoadProfiles(Config{Enabled: true, Influence: 1, SyntheticFallback: true}, catalog,
		map[model.EdgeID]*Profile{confirmedRoad.ID: approved})
	if actual := network.Profile(confirmedRoad); actual != approved {
		t.Fatal("estimated corridor overtook a confirmed binding")
	}
	busy := network.Profile(road(1, "primary", "улица Энтузиастов"))
	quiet := network.Profile(road(2, "primary", "Дальняя улица"))
	primary := network.Profile(road(3, "primary", ""))
	secondary := network.Profile(road(4, "secondary", ""))
	if busy == nil || quiet == nil || !busy.Estimated || !quiet.Estimated || busy.ID == quiet.ID || primary.ID == secondary.ID {
		t.Fatalf("missing differentiated road estimates: %+v, %+v", busy, quiet)
	}
	peakLoad := func(day Day) float64 {
		var peak float64
		for _, level := range day {
			peak = max(level.Load, peak)
		}
		return peak
	}
	if math.Abs(peakLoad(busy.Weekday)-1.15) > 1e-9 || math.Abs(peakLoad(quiet.Weekday)-.19) > 1e-9 {
		t.Fatal("historical corridor load anchors were not retained")
	}
	weekday := time.Date(2026, 11, 23, 13, 0, 0, 0, time.UTC)
	weekend := weekday.AddDate(0, 0, 5)
	if At(weekday).Interpolate(busy).Load <= At(weekend).Interpolate(busy).Load ||
		network.TravelSeconds(busy, weekday, 300) <= network.TravelSeconds(quiet, weekday, 300) ||
		At(weekday).Interpolate(primary).Load <= At(weekday).Interpolate(secondary).Load ||
		At(weekday).Interpolate(busy) == At(weekday.Add(15*time.Minute)).Interpolate(busy) {
		t.Fatal("weekday, weekend, class or quarter-hour profile differences not applied")
	}
}

func TestBindingRequiresAnApprovedDirection(t *testing.T) {
	bbox := geo.BBox{South: 61, North: 62, West: 73, East: 74}
	graph, err := roadnet.Build(&osm.Data{
		Nodes: map[int64]osm.Node{
			1: {ID: 1, Lat: 61.1, Lon: 73.1},
			2: {ID: 2, Lat: 61.1, Lon: 73.2},
			3: {ID: 3, Lat: 61.2, Lon: 73.2},
		},
		Ways: []osm.Way{
			{ID: 9, Nodes: []int64{1, 2}, Tags: map[string]string{"highway": "primary", "name": "улица Ленина"}},
			{ID: 10, Nodes: []int64{2, 3}, Tags: map[string]string{"highway": "secondary", "name": "улица Чехова"}},
		},
	}, bbox)
	if err != nil {
		t.Fatal(err)
	}
	profile := &Profile{ID: "test", Road: "ленина", Cross: "чехова"}
	catalog := &Catalog{Profiles: map[string]*Profile{profile.ID: profile}}
	candidates := Candidates(catalog, graph, nil)
	if len(candidates) != 1 || len(candidates[0].Adjacent) != 2 {
		t.Fatalf("no candidate edges on both sides of junction: %+v", candidates)
	}
	binding := `{"profile_id":"test","edge":{"way":9,"from":1,"to":2}}`
	approved, err := LoadBindings(strings.NewReader(`{"bindings":[`+binding+`]}`), catalog, graph)
	if err != nil {
		t.Fatal(err)
	}
	if approved[model.EdgeID{Way: 9, From: 1, To: 2}] != profile || approved[model.EdgeID{Way: 9, From: 2, To: 1}] != nil {
		t.Fatalf("wrong directed binding: %v", approved)
	}
	for _, input := range []string{
		`{"bindings":[` + binding + `,` + binding + `]}`,
		`{"bindings":[{"profile_id":"test","edge":{"way":9,"from":1,"to":3}}]}`,
	} {
		if _, err := LoadBindings(strings.NewReader(input), catalog, graph); err == nil {
			t.Fatalf("accepted invalid binding %s", input)
		}
	}
}

func TestSyntheticFallbackOnlyAppliesToUnmappedArterials(t *testing.T) {
	var fallback, confirmed Profile
	fallback.ID, confirmed.ID = FallbackID, "approved"
	for i := range Slots {
		fallback.Weekday[i], confirmed.Weekday[i] = Level{.75, 1}, Level{.5, 1}
	}
	line := geo.NewPolyline([]geo.Point{{Lat: 61, Lon: 73}, {Lat: 61, Lon: 74}, {Lat: 62, Lon: 74}, {Lat: 62, Lon: 73}})
	arterial := model.EdgeID{Way: 11, From: 1, To: 2}
	route := &model.Route{
		ID: "test", Line: line,
		SegmentRoads: []model.RoadEdge{
			{ID: arterial, Highway: "primary"},
			{ID: model.EdgeID{Way: 12, From: 2, To: 3}, Highway: "primary_link"},
			{ID: model.EdgeID{Way: 13, From: 3, To: 4}, Highway: "residential"},
		},
	}
	catalog := &Catalog{Profiles: map[string]*Profile{confirmed.ID: &confirmed}, Fallback: &fallback}
	approved := map[model.EdgeID]*Profile{arterial: &confirmed}
	at := time.Date(2026, 11, 23, 3, 0, 0, 0, time.UTC)
	for _, test := range []struct {
		fallback bool
		want     [3]float64
	}{
		{true, [3]float64{.5, .75, 1}},
		{false, [3]float64{.5, 1, 1}},
	} {
		net := NewNetwork(Config{Enabled: true, Influence: 1, SyntheticFallback: test.fallback}, catalog, approved, []*model.Route{route})
		for i, want := range test.want {
			if got := net.Factor(route.ID, i, at); got != want {
				t.Errorf("fallback=%t, segment %d: got %v, want %v", test.fallback, i, got, want)
			}
		}
	}
}
