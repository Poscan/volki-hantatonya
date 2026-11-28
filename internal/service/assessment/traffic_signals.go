package assessment

import (
	"slices"
	"sort"
	"time"

	"surgut-transit/internal/model"
	"surgut-transit/internal/service/routes"
	"surgut-transit/internal/trafficsignal"
	"surgut-transit/pkg/geo"
)

type SignalWait struct {
	Matched        bool    `json:"matched"`
	PlannedSeconds float64 `json:"plannedSeconds"`
	ActualSeconds  float64 `json:"actualSeconds"`
}

type signalPath struct {
	line      geo.Polyline
	distances []float64
	passes    []model.SignalPass
}

type signalDetour struct {
	first, end int
	signalPath
}

func routeSignalPath(route *model.Route, distances []float64) signalPath {
	passes := route.Signals
	if len(passes) > 0 && passes[0].Distance == 0 {
		// The loop matcher stores a crossing on the closing edge at zero.
		passes = append(slices.Clone(passes[1:]), model.SignalPass{
			Distance: route.Length(), Offset: passes[0].Offset,
		})
	}
	return signalPath{line: route.Line, distances: distances, passes: passes}
}

// The detector can recognize known road signals from map coordinates alone.
func knownSignalPosition(route *model.Route, matcher *routes.SignalMatcher) func(geo.Point) bool {
	bound := make(map[geo.Point]bool, len(route.Signals))
	for _, pass := range route.Signals {
		position, _ := route.Line.At(pass.Distance)
		bound[position] = true
	}
	return func(position geo.Point) bool {
		return bound[position] || (matcher != nil && matcher.IsSignal(position))
	}
}

type signalHold struct {
	distance float64
	arrival  time.Time
	wait     time.Duration
}

// applySignalWaits adds real waits to a movement timeline before GPS events.
// Added observations belong to the same movement slot for GPS corruption.
func applySignalWaits(samples []Sample, before, after map[int][]Sample, route signalPath, detours []signalDetour) time.Duration {
	var total time.Duration
	lastDetourEnd := -1
	for i := range samples {
		var next time.Time
		if i+1 < len(samples) {
			next = samples[i+1].At
			if lead := before[i+1]; len(lead) > 0 {
				next = lead[0].At
			}
		}
		samples[i].At = samples[i].At.Add(total)
		for j := range before[i] {
			before[i][j].At = before[i][j].At.Add(total)
		}
		if next.IsZero() {
			break
		}
		next = next.Add(total)
		path, index := route, i
		includeEnd := i+1 == len(samples)-1
		if len(detours) > 0 && i == detours[0].end {
			lastDetourEnd = i
			detours = detours[1:]
		}
		skipStart := lastDetourEnd >= 0 && route.distances[i] == route.distances[lastDetourEnd]
		if len(detours) > 0 && i >= detours[0].first {
			detour := detours[0]
			path, index = detour.signalPath, i-detour.first
			includeEnd = i+1 == detour.end
			skipStart = false
		}
		from, to := path.distances[index], path.distances[index+1]
		holds, wait := signalHolds(path.passes, from, to, samples[i].At, next, includeEnd, skipStart)
		if wait > 0 && after != nil {
			start := samples[i]
			if holds[0].arrival.Equal(start.At) {
				samples[i].SpeedKMH = 0
			}
			after[i] = signalObservations(path.line, start, samples[i+1], from, to, next, holds)
		} else {
			for j := range after[i] {
				after[i][j].At = after[i][j].At.Add(total)
			}
		}
		total += wait
	}
	return total
}

func signalHolds(passes []model.SignalPass, from, to float64, at, next time.Time, includeEnd, skipStart bool) ([]signalHold, time.Duration) {
	if to <= from || len(passes) == 0 {
		return nil, 0
	}
	first := sort.Search(len(passes), func(i int) bool {
		return passes[i].Distance > from || (!skipStart && passes[i].Distance == from)
	})
	var holds []signalHold
	var total time.Duration
	for _, pass := range passes[first:] {
		if pass.Distance > to || (!includeEnd && pass.Distance == to) {
			break
		}
		fraction := (pass.Distance - from) / (to - from)
		arrival := at.Add(time.Duration(float64(next.Sub(at))*fraction) + total)
		if wait := trafficsignal.WaitUntilGreen(arrival, pass.Offset); wait > 0 {
			holds = append(holds, signalHold{pass.Distance, arrival, wait})
			total += wait
		}
	}
	return holds, total
}

// Keep observations at most one SampleInterval apart during physical waits.
func signalObservations(line geo.Polyline, start, end Sample, from, to float64, next time.Time, holds []signalHold) []Sample {
	var samples []Sample
	last := start.At
	movementFrom, movementAt := from, last
	appendAt := func(at time.Time, distance, speed float64) {
		position, bearing := line.At(distance)
		samples = append(samples, Sample{At: at, Position: position, Bearing: bearing, SpeedKMH: speed})
		last = at
	}
	moveUntil := func(at time.Time, distance float64) {
		for tick := last.Add(SampleInterval); tick.Before(at); tick = tick.Add(SampleInterval) {
			fraction := float64(tick.Sub(movementAt)) / float64(at.Sub(movementAt))
			d := movementFrom + fraction*(distance-movementFrom)
			speed := start.SpeedKMH + (d-from)/(to-from)*(end.SpeedKMH-start.SpeedKMH)
			appendAt(tick, d, speed)
		}
	}
	for _, hold := range holds {
		moveUntil(hold.arrival, hold.distance)
		release := hold.arrival.Add(hold.wait)
		for tick := hold.arrival; tick.Before(release); tick = tick.Add(SampleInterval) {
			if tick.After(last) {
				appendAt(tick, hold.distance, 0)
			}
		}
		if hold.distance < to {
			appendAt(release, hold.distance, 0)
		}
		next = next.Add(hold.wait)
		movementFrom, movementAt = hold.distance, release
	}
	moveUntil(next, to)
	return samples
}
