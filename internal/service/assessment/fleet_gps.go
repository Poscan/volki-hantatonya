package assessment

import (
	"math/rand/v2"
	"slices"
	"time"
)

type gpsWindow struct {
	first int
	last  int
}

const (
	minGPSGapSamples = 4
	maxGPSGapSamples = 12
)

// AddRandomGPSGaps schedules one outage on a random trip on each selected
// route before playback begins. A third of the routes with eligible trips
// participate, rounded up. Selection uses the stable order of the plans.
func (d *LiveDemo) AddRandomGPSGaps(seed uint64) {
	type tripWindows struct {
		trip    *replayTrip
		windows []gpsWindow
	}
	routeOrder := []string{}
	eligible := map[string][]tripWindows{}
	for i := range d.trips {
		trip := &d.trips[i]
		windows := gpsWindows(trip.samples)
		if len(windows) == 0 {
			continue
		}
		id := trip.plan.RouteID
		if len(eligible[id]) == 0 {
			routeOrder = append(routeOrder, id)
		}
		eligible[id] = append(eligible[id], tripWindows{trip, windows})
	}

	random := rand.New(rand.NewPCG(seed, seed^0xc58f1a7b623d0e49))
	for _, index := range random.Perm(len(routeOrder))[:(len(routeOrder)+2)/3] {
		candidates := eligible[routeOrder[index]]
		picked := candidates[random.IntN(len(candidates))]
		window := picked.windows[random.IntN(len(picked.windows))]
		length := minGPSGapSamples + random.IntN(min(maxGPSGapSamples, window.last-window.first+1)-minGPSGapSamples+1)
		first := window.first + random.IntN(window.last-window.first-length+2)
		end := first + length
		trip := picked.trip
		trip.labels = append(trip.labels, Event{Kind: EventGPSGap, From: trip.samples[first].At, To: trip.samples[end].At})
		slices.SortStableFunc(trip.labels, func(a, b Event) int { return a.From.Compare(b.From) })
		trip.samples = slices.Delete(trip.samples, first, end)
	}
}

// Keep both boundary observations, leave stop evidence intact, and avoid
// merging a new outage with one already present in the scenario.
func gpsWindows(samples []Sample) []gpsWindow {
	var windows []gpsWindow
	first := 1
	for i := 1; i < len(samples); i++ {
		if i+1 < len(samples) && samples[i].SpeedKMH > 3 &&
			samples[i].At.Sub(samples[i-1].At) == SampleInterval &&
			samples[i+1].At.Sub(samples[i].At) == SampleInterval {
			continue
		}
		if i-first >= minGPSGapSamples {
			windows = append(windows, gpsWindow{first: first, last: i - 1})
		}
		first = i + 1
	}
	return windows
}

// For large playback steps, emit a frame at each outage edge so the map
// always has a chance to display both the last known position and recovery.
func (d *LiveDemo) NextFrameAt(at time.Time, step time.Duration) time.Time {
	next := at.Add(step)
	for _, transition := range d.gpsTransitions {
		if transition.After(at) && transition.Before(next) {
			next = transition
		}
	}
	return next
}
