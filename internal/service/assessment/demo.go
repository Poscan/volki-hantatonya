package assessment

import (
	"math"
	"slices"
	"sort"
	"time"

	"surgut-transit/internal/model"
	"surgut-transit/internal/roadnet"
	"surgut-transit/pkg/geo"
)

const (
	Normal        = "normal"
	Incidents     = "incidents"
	deviationKind = "deviation"
	demoDelay     = 75 * time.Second
)

type Event struct {
	Kind      string    `json:"kind"`
	From      time.Time `json:"from"`
	To        time.Time `json:"to"`
	StopIndex *int      `json:"stopIndex,omitempty"`
}

type Trip struct {
	ID          string       `json:"id"`
	VehicleID   string       `json:"vehicleId"`
	RouteID     string       `json:"routeId"`
	Scenario    string       `json:"scenario"`
	PlannedAt   time.Time    `json:"plannedAt"`
	Path        []geo.Point  `json:"path"`
	Telemetry   []Sample     `json:"telemetry"`
	Injected    []Event      `json:"injected"`
	Report      Report       `json:"report"`
	RoadDetours []RoadDetour `json:"roadDetours,omitempty"`
}

type checkpoint struct {
	name     string
	distance float64
}

// Demo generates a single circuit with a fixed schedule. Only its GPS samples
// are passed to Analyze. Injected events are kept as independent reference data.
func Demo(route *model.Route, scenario string, start time.Time, threshold float64, graph *roadnet.Graph) Trip {
	checkpoints, samples, labels, roadDetours := generateTrip(route, scenario, start, threshold, graph)
	trip := Trip{
		ID: route.ID + "-" + scenario, VehicleID: "demo-01", RouteID: route.ID, Scenario: scenario,
		PlannedAt: start, Path: route.Line.Points, Telemetry: samples, Injected: labels, RoadDetours: roadDetours,
	}
	trip.Report = Analyze(route.Line, route.SegmentStreet, checkpoints, samples, threshold)
	return trip
}

func generateTrip(route *model.Route, scenario string, start time.Time, threshold float64, graph *roadnet.Graph) ([]Checkpoint, []Sample, []Event, []RoadDetour) {
	checkpoints, samples := generateBaseline(route, start, nil)
	labels := []Event{}
	var roadDetours []RoadDetour
	if scenario == Incidents {
		samples, labels, roadDetours = inject(samples, route.Line, threshold, graph)
		// Reference arrivals use the planned schedule and injected waits,
		// before the detector sees GPS. The loop preserves all scheduled stops.
		for i, stop := range checkpoints {
			arrival := stop.Planned.Add(demoDelay)
			if len(roadDetours) > 0 && arrival.After(roadDetours[0].From) {
				arrival = arrival.Add(roadDetours[0].To.Sub(roadDetours[0].From))
			}
			labels = append(labels, Event{Kind: LateArrivalKind, From: arrival, To: arrival, StopIndex: &i})
		}
		sort.SliceStable(labels, func(i, j int) bool { return labels[i].From.Before(labels[j].From) })
	}
	return checkpoints, samples, labels, roadDetours
}

// Movement slots stay on the five-second clock before waits or event effects.
func generateBaseline(route *model.Route, start time.Time, distances *[]float64) ([]Checkpoint, []Sample) {
	var stops []checkpoint
	for _, stop := range route.Stops {
		stops = append(stops, checkpoint{stop.Name, stop.Distance})
	}
	if len(stops) == 0 {
		stops = []checkpoint{
			{"Контрольная точка 1", route.Length() / 4},
			{"Контрольная точка 2", route.Length() / 2},
			{"Контрольная точка 3", route.Length() * 3 / 4},
		}
	}
	var checkpoints []Checkpoint
	var samples []Sample
	distance, offset := 0.0, time.Duration(0)
	for _, stop := range stops {
		samples = appendLeg(samples, route.Line, distance, stop.distance, start.Add(offset), distances)
		last := samples[len(samples)-1]
		checkpoints = append(checkpoints, Checkpoint{Name: stop.name, Position: last.Position, Planned: last.At})
		for i := 1; i <= 3; i++ {
			last.At = last.At.Add(SampleInterval)
			samples = append(samples, last)
			if distances != nil {
				*distances = append(*distances, stop.distance)
			}
		}
		distance, offset = stop.distance, last.At.Sub(start)
	}
	samples = appendLeg(samples, route.Line, distance, route.Length(), start.Add(offset), distances)
	return checkpoints, samples
}

func appendLeg(samples []Sample, path geo.Polyline, from, to float64, at time.Time, distances *[]float64) []Sample {
	const metersPerStep = 45
	steps := max(1, int(math.Ceil((to-from)/metersPerStep)))
	first := 0
	if len(samples) != 0 {
		first = 1 // the last dwell sample already covers the first instant
	}
	for i := first; i <= steps; i++ {
		progress := float64(i) / float64(steps)
		distance := from + (to-from)*progress*progress*(3-2*progress)
		position, bearing := path.At(distance)
		if distances != nil {
			*distances = append(*distances, distance)
		}
		speed := (to - from) * 6 * progress * (1 - progress) / float64(steps) / SampleInterval.Seconds()
		samples = append(samples, Sample{
			At: at.Add(time.Duration(i) * SampleInterval), Position: position, Bearing: bearing, SpeedKMH: speed * 3.6,
		})
	}
	return samples
}

func inject(samples []Sample, path geo.Polyline, threshold float64, graph *roadnet.Graph) ([]Sample, []Event, []RoadDetour) {
	event := func(kind string, first, last int) Event {
		return Event{Kind: kind, From: samples[first].At, To: samples[last].At}
	}
	delayFrom := samples[0].At
	for i := range samples {
		samples[i].At = samples[i].At.Add(demoDelay)
	}
	events := []Event{{Kind: "late_start", From: delayFrom, To: samples[0].At}}
	last := len(samples) - 1
	if last < 25 {
		return samples, events, nil
	}

	outlier := movingWindow(samples, last/8, 1, last/5-1, 1)
	gap := movingWindow(samples, last*83/100, last*75/100, last-1, 3)
	samples, detour := insertPresetDetour(graph, path, samples, threshold)
	var roadDetours []RoadDetour
	if len(detour.Path) > 0 {
		roadDetours = append(roadDetours, detour)
		events = append(events, Event{Kind: deviationKind, From: detour.From, To: detour.To},
			Event{Kind: EventReturn, From: detour.To, To: detour.To})
		if gap >= 0 {
			gap += int(detour.To.Sub(detour.From) / SampleInterval)
		}
	}
	if outlier >= 0 {
		samples[outlier].Position = shift(samples[outlier].Position, 340, 340)
		events = append(events, event(EventGPSSpike, outlier, outlier))
	}
	if gap >= 0 {
		events = append(events, event(EventGPSGap, gap, gap+2))
		samples = append(samples[:gap:gap], samples[gap+3:]...)
	}
	return samples, events, roadDetours
}

// Insert a road loop at a moving observation so every scheduled stop remains
// in the track. The bus rejoins at the departure point before continuing.
func insertPresetDetour(graph *roadnet.Graph, path geo.Polyline, samples []Sample, threshold float64) ([]Sample, RoadDetour) {
	if graph == nil {
		return samples, RoadDetour{}
	}
	last := len(samples) - 1
	const maximumDetourKMH = 70
	for _, percent := range []int{40, 30, 52, 62, 70, 22} {
		index := movingWindow(samples, last*percent/100, last/5, last*75/100-1, 1)
		if index < 0 {
			break
		}
		anchor := samples[index]
		for _, steps := range []int{24, 36, 48, 60, 72} {
			loop := make([]Sample, steps+1)
			loop[0], loop[steps] = anchor, anchor
			geometry, err := applyDetour(graph, path, loop, threshold+25, nil)
			if err != nil {
				break
			}
			if slices.ContainsFunc(loop, func(sample Sample) bool {
				return sample.SpeedKMH <= 3 || sample.SpeedKMH > maximumDetourKMH
			}) || !sustainedExcursion(path, loop, threshold) {
				continue
			}

			duration := time.Duration(steps) * SampleInterval
			for i := range loop {
				loop[i].At = anchor.At.Add(time.Duration(i) * SampleInterval)
			}
			track := make([]Sample, 0, len(samples)+steps)
			track = append(track, samples[:index]...)
			track = append(track, loop...)
			for _, sample := range samples[index+1:] {
				sample.At = sample.At.Add(duration)
				track = append(track, sample)
			}
			return track, RoadDetour{From: anchor.At, To: anchor.At.Add(duration), Path: geometry.line.Points}
		}
	}
	return samples, RoadDetour{}
}

// Require one sustained excursion with margin for sampling and GPS smoothing.
func sustainedExcursion(path geo.Polyline, samples []Sample, threshold float64) bool {
	var consecutive, sections, withMargin int
	var sustained bool
	for _, sample := range samples {
		distance, _ := nearest(path.Points, sample.Position)
		if distance <= threshold {
			consecutive = 0
		} else {
			consecutive++
			if consecutive == 3 {
				sections++
			}
		}
		if distance <= threshold+15 {
			withMargin = 0
		} else {
			withMargin++
			sustained = sustained || withMargin == 4
		}
	}
	return sections == 1 && sustained
}

// movingWindow finds the nearest window of moving observations inside the
// given part of the timeline, away from low-speed evidence of a stop visit.
func movingWindow(samples []Sample, target, from, to, size int) int {
	best, distance := -1, len(samples)
	continuous := 0
	for i := from; i <= to; i++ {
		if samples[i].SpeedKMH <= 3 {
			continuous = 0
			continue
		}
		continuous++
		if continuous < size {
			continue
		}
		first := i - size + 1
		offset := max(first-target, target-first)
		if offset < distance {
			best, distance = first, offset
		}
	}
	return best
}

func shift(p geo.Point, north, east float64) geo.Point {
	const metersPerDegree = 111195.08
	return geo.Point{Lat: p.Lat + north/metersPerDegree, Lon: p.Lon + east/(metersPerDegree*math.Cos(p.Lat*math.Pi/180))}
}
