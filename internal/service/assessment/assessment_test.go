package assessment

import (
	"testing"
	"time"

	"surgut-transit/internal/model"
	"surgut-transit/pkg/geo"
)

func TestDemoScenarios(t *testing.T) {
	line := geo.NewPolyline([]geo.Point{
		{Lat: 61.25, Lon: 73.35}, {Lat: 61.25, Lon: 73.37},
		{Lat: 61.26, Lon: 73.37}, {Lat: 61.26, Lon: 73.35},
		{Lat: 61.25, Lon: 73.35},
	})
	route := &model.Route{ID: "42", Line: line}
	start := time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)

	normal := Demo(route, Normal, start, 65)
	if report := normal.Report; !report.Passed || report.Visited != 3 || len(report.Deviations) != 0 {
		t.Fatalf("normal report: %+v", report)
	}

	incidents := Demo(route, Incidents, start, 65)
	if report := incidents.Report; report.Passed || len(report.Deviations) != 2 ||
		report.Stops[0].Status != "late" {
		t.Fatalf("incident report: %+v", report)
	}
	if len(incidents.Injected) != 5+len(normal.Report.Stops) || len(incidents.Telemetry) != len(normal.Telemetry)-3 {
		t.Fatalf("unexpected injected events %+v", incidents.Injected)
	}
}

func TestOneDwellDoesNotCountAsTwoVisits(t *testing.T) {
	position := geo.Point{Lat: 61.25, Lon: 73.35}
	other := geo.Point{Lat: 61.26, Lon: 73.35}
	path := geo.NewPolyline([]geo.Point{position, other, position})
	start := time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)
	second := start.Add(2 * time.Minute)
	stops := []Checkpoint{
		{Name: "Первый проезд", Position: position, Planned: start},
		{Name: "Второй проезд", Position: position, Planned: second},
	}
	samples := []Sample{
		{At: start, Position: position},
		{At: start.Add(SampleInterval), Position: position},
		{At: start.Add(2 * SampleInterval), Position: other, SpeedKMH: 25},
		{At: second, Position: position},
	}
	report := Analyze(path, nil, stops, samples, 65)
	if !report.Passed || report.Visited != 2 || !report.Stops[1].Actual.Equal(second) {
		t.Fatalf("report: %+v", report)
	}
}

func TestLongGPSGapDoesNotJoinExcursions(t *testing.T) {
	a, b := geo.Point{Lat: 61.25, Lon: 73.35}, geo.Point{Lat: 61.26, Lon: 73.35}
	off := geo.Point{Lat: 61.25, Lon: 73.37}
	start := time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)
	var samples []Sample
	for _, s := range []int{0, 5, 10, 40, 45, 50} {
		samples = append(samples, Sample{At: start.Add(time.Duration(s) * time.Second), Position: off})
	}
	report := Analyze(geo.NewPolyline([]geo.Point{a, b}), nil, nil, samples, 65)
	if len(report.Deviations) != 2 || report.Deviations[0].EndIndex != 2 || report.Deviations[1].StartIndex != 3 {
		t.Fatalf("deviations: %+v", report.Deviations)
	}
}

func TestNearbyStopsCanHaveSeparateDwells(t *testing.T) {
	a := geo.Point{Lat: 61.25, Lon: 73.35}
	b := geo.Point{Lat: 61.25015, Lon: 73.35}
	start := time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)
	second := start.Add(2 * SampleInterval)
	stops := []Checkpoint{{Name: "A", Position: a, Planned: start}, {Name: "B", Position: b, Planned: second}}
	samples := []Sample{
		{At: start, Position: a},
		{At: start.Add(SampleInterval), Position: a},
		{At: second, Position: b},
		{At: second.Add(SampleInterval), Position: b},
	}
	report := Analyze(geo.NewPolyline([]geo.Point{a, b}), nil, stops, samples, 65)
	if !report.Passed || report.Visited != 2 || !report.Stops[1].Actual.Equal(second) {
		t.Fatalf("report: %+v", report)
	}
}
