package assessment

import (
	"math"
	"sort"
	"time"

	"surgut-transit/internal/model"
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
	ID        string      `json:"id"`
	VehicleID string      `json:"vehicleId"`
	RouteID   string      `json:"routeId"`
	Scenario  string      `json:"scenario"`
	PlannedAt time.Time   `json:"plannedAt"`
	Path      []geo.Point `json:"path"`
	Telemetry []Sample    `json:"telemetry"`
	Injected  []Event     `json:"injected"`
	Report    Report      `json:"report"`
}

type checkpoint struct {
	name     string
	distance float64
}

// Demo generates a single circuit with a fixed schedule. Only its GPS samples
// are passed to Analyze. Injected events are kept as independent reference data.
func Demo(route *model.Route, scenario string, start time.Time, threshold float64) Trip {
	checkpoints, samples, labels := generateTrip(route, scenario, start)
	trip := Trip{
		ID: route.ID + "-" + scenario, VehicleID: "demo-01", RouteID: route.ID, Scenario: scenario,
		PlannedAt: start, Path: route.Line.Points, Telemetry: samples, Injected: labels,
	}
	trip.Report = Analyze(route.Line, route.SegmentStreet, checkpoints, samples, threshold)
	return trip
}

func generateTrip(route *model.Route, scenario string, start time.Time) ([]Checkpoint, []Sample, []Event) {
	checkpoints, samples := generateBaseline(route, start, nil)
	labels := []Event{}
	if scenario == Incidents {
		samples, labels = inject(samples, route.Line)
		// The scenario moves scheduled arrivals by the same fixed delay as the
		// departure. Label them from the plan, before checking GPS arrivals.
		for i, stop := range checkpoints {
			arrival := stop.Planned.Add(demoDelay)
			labels = append(labels, Event{Kind: LateArrivalKind, From: arrival, To: arrival, StopIndex: &i})
		}
		sort.SliceStable(labels, func(i, j int) bool { return labels[i].From.Before(labels[j].From) })
	}
	return checkpoints, samples, labels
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

func inject(samples []Sample, path geo.Polyline) ([]Sample, []Event) {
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
		return samples, events
	}

	// Keep the preset excursions and GPS artifacts between stops. Their
	// reference outcome is a late arrival at every stop after the late start.
	for _, band := range [][3]int{{32, 20, 49}, {62, 50, 74}} {
		first := movingWindow(samples, last*band[0]/100-3, last*band[1]/100, last*band[2]/100, 7)
		if first < 0 {
			continue
		}
		end := first + 6
		center := samples[first+3].Position
		north, east := 0.0, 0.0
		best := 0.0
		for direction := range 8 {
			angle := float64(direction) * math.Pi / 4
			n, e := math.Cos(angle), math.Sin(angle)
			distance, _ := nearest(path.Points, shift(center, n*260, e*260))
			if distance > best {
				north, east, best = n, e, distance
			}
		}
		for i := first; i <= end; i++ {
			meters := 260 * math.Sin(math.Pi*float64(i-first+1)/8)
			samples[i].Position = shift(samples[i].Position, north*meters, east*meters)
		}
		events = append(events, event(deviationKind, first, end))
	}
	outlier := movingWindow(samples, last/8, 1, last/5-1, 1)
	if outlier >= 0 {
		samples[outlier].Position = shift(samples[outlier].Position, 340, 340)
		events = append(events, event(EventGPSSpike, outlier, outlier))
	}
	gap := movingWindow(samples, last*83/100, last*75/100, last-1, 3)
	if gap >= 0 {
		events = append(events, event(EventGPSGap, gap, gap+2))
		samples = append(samples[:gap:gap], samples[gap+3:]...)
	}
	return samples, events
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
