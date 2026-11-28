package assessment

import (
	"math"
	"time"

	tripmodel "surgut-transit/internal/model/trip"

	routemodel "surgut-transit/internal/model/route"
	"surgut-transit/pkg/geo"
)

// Analyzer processes one trip. Feed its original observations once in
// nondecreasing timestamp order and retain them for export and report indices.
type Analyzer struct {
	path        geo.Polyline
	streets     []string
	checkpoints []tripmodel.Checkpoint
	rules       Rules
	isSignal    func(geo.Point) bool

	left       tripmodel.Sample
	pending    tripmodel.Sample
	hasPending bool
	finished   bool
	observed   []tripmodel.Sample
	gaps       []tripmodel.Gap
	deviations []tripmodel.Deviation
	active     tripmodel.Deviation
}

func newAnalyzer(path geo.Polyline, streets []string, checkpoints []tripmodel.Checkpoint, rules Rules) *Analyzer {
	if len(path.Cum) != len(path.Points) {
		path = geo.NewPolyline(path.Points)
	}
	return &Analyzer{
		path: path, streets: streets, checkpoints: checkpoints, rules: rules,
		active: tripmodel.Deviation{StartIndex: -1},
	}
}

// AnalyzeSimulationTrip evaluates observations from the map simulator.
func AnalyzeSimulationTrip(route *routemodel.Route, checkpoints []tripmodel.Checkpoint, samples []tripmodel.Sample, finished bool, rules Rules) tripmodel.Report {
	analyzer := newAnalyzer(route.Line, route.SegmentStreet, checkpoints, rules)
	analyzer.isSignal = signalPositions(route)
	for _, sample := range samples {
		analyzer.Add(sample)
	}
	return analyzer.Report(finished)
}

// Add buffers one observation as lookahead for the smoother. A finished
// analyzer ignores further input.
func (a *Analyzer) Add(sample tripmodel.Sample) {
	if a.finished {
		return
	}
	if a.hasPending {
		index := len(a.observed)
		if sample.At.Sub(a.pending.At) > MaxSampleGap {
			a.gaps = append(a.gaps, tripmodel.Gap{
				BeforeIndex: index, AfterIndex: index + 1, From: a.pending.At, To: sample.At,
			})
		}
		position := a.pending.Position
		if index > 0 {
			position = smoothPosition(a.left, a.pending, sample)
		}
		a.commit(position)
		a.left = a.pending
	}
	a.pending = sample
	a.hasPending = true
}

// Report returns a snapshot. Pass true once all raw observations have been
// added to flush the final point and close the analyzer.
func (a *Analyzer) Report(finished bool) tripmodel.Report {
	if finished && !a.finished {
		if a.hasPending {
			a.commit(a.pending.Position)
		}
		a.finished = true
	}
	return a.buildReport(a.finished)
}

func smoothPosition(left, current, right tripmodel.Sample) geo.Point {
	before, after := current.At.Sub(left.At), right.At.Sub(current.At)
	if before <= 0 || after <= 0 || before > MaxSampleGap || after > MaxSampleGap {
		return current.Position
	}
	predicted := geo.Lerp(left.Position, right.Position, float64(before)/float64(before+after))
	residual := geo.Distance(current.Position, predicted)
	toLeft := geo.Distance(left.Position, current.Position)
	toRight := geo.Distance(current.Position, right.Position)
	// A large jump and immediate return between nearby observations is a spike.
	if residual > 100 && min(toLeft, toRight) > 100 &&
		geo.Distance(left.Position, right.Position) < min(toLeft, toRight)/2 {
		return predicted
	}
	// Reduce local jitter while preserving sharp turns and the edges of a dwell.
	if residual <= 20 && min(toLeft, toRight) > stationaryRadiusM {
		return geo.Lerp(current.Position, predicted, 0.25)
	}
	return current.Position
}

func (a *Analyzer) commit(position geo.Point) {
	raw := a.pending
	index := len(a.observed)
	sample := raw
	sample.Position = position
	a.observed = append(a.observed, sample)
	if len(a.path.Points) == 0 {
		return
	}

	var east, north float64
	if raw.SpeedKMH > 3 && !math.IsNaN(raw.Bearing) && !math.IsInf(raw.Bearing, 0) {
		east, north = math.Sincos(raw.Bearing * (math.Pi / 180))
	}
	distance, segment, fraction := nearestProjection(a.path.Points, position, east, north)
	if distance <= a.rules.ThresholdM {
		a.endDeviation()
		return
	}
	// Smoothing cannot spread one odd observation into corroborating observations.
	if position != raw.Position {
		rawDistance, _ := nearest(a.path.Points, raw.Position)
		if rawDistance <= a.rules.ThresholdM {
			a.endDeviation()
			return
		}
	}
	if a.active.StartIndex >= 0 {
		previous := a.observed[index-1]
		gap := sample.At.Sub(previous.At)
		if gap > MaxSampleGap {
			a.endDeviation()
		} else if previous.Position != position {
			// Fill short gaps at the nominal cadence. Interpolated positions
			// can break continuity but cannot start or extend an event on their own.
			for elapsed := tripmodel.SampleInterval; elapsed < gap; elapsed += tripmodel.SampleInterval {
				point := geo.Lerp(previous.Position, position, float64(elapsed)/float64(gap))
				distance, _ := nearest(a.path.Points, point)
				if distance <= a.rules.ThresholdM {
					a.endDeviation()
					break
				}
			}
		}
	}
	planned := &tripmodel.PlannedRoutePosition{Position: a.path.Points[0], SegmentIndex: segment, SampleIndex: index}
	if segment >= 0 {
		planned.Position = geo.Lerp(a.path.Points[segment], a.path.Points[segment+1], fraction)
		planned.DistanceM = a.path.Cum[segment] + fraction*(a.path.Cum[segment+1]-a.path.Cum[segment])
	}
	if a.active.StartIndex < 0 {
		a.active.StartIndex = index
		a.active.PlannedStart = planned
	}
	a.active.EndIndex = index
	a.active.PlannedEnd = planned
	a.active.DurationSeconds = int(sample.At.Sub(a.observed[a.active.StartIndex].At).Seconds())
	if distance > a.active.MaxDistanceM {
		a.active.MaxDistanceM = distance
		a.active.PlannedPeak = planned
		a.active.Street = ""
		if segment >= 0 && segment < len(a.streets) {
			a.active.Street = a.streets[segment]
		}
	}
}

func (a *Analyzer) confirmedDeviation() bool {
	if a.active.StartIndex < 0 {
		return false
	}
	elapsed := a.observed[a.active.EndIndex].At.Sub(a.observed[a.active.StartIndex].At)
	return elapsed > 0 && elapsed >= time.Duration(a.rules.MinDeviationSeconds)*time.Second
}

func (a *Analyzer) endDeviation() {
	if a.confirmedDeviation() {
		a.deviations = append(a.deviations, a.active)
	}
	a.active = tripmodel.Deviation{StartIndex: -1}
}

// signalPositions — признак, что точка стоит на стоп-линии светофора маршрута:
// ожидание там не считается задержкой.
func signalPositions(route *routemodel.Route) func(geo.Point) bool {
	bound := make(map[geo.Point]bool, len(route.Signals))
	for _, pass := range route.Signals {
		position, _ := route.Line.At(pass.Distance)
		bound[position] = true
	}

	return func(position geo.Point) bool { return bound[position] }
}
