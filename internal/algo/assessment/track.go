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
	progress   routeProgress
	progressM  []float64
	distancesM []float64
	onRoute    *tripmodel.PlannedRoutePosition
}

func newAnalyzer(path geo.Polyline, streets []string, checkpoints []tripmodel.Checkpoint, rules Rules) *Analyzer {
	if len(path.Cum) != len(path.Points) {
		path = geo.NewPolyline(path.Points)
	}
	return &Analyzer{
		path: path, streets: streets, checkpoints: checkpoints, rules: rules,
		active: tripmodel.Deviation{StartIndex: -1}, progress: routeProgress{path: path},
	}
}

// AnalyzeSimulationTrip evaluates observations from the map simulator.
func AnalyzeSimulationTrip(route *routemodel.Route, checkpoints []tripmodel.Checkpoint, samples []tripmodel.Sample, finished bool, rules Rules) TripAnalysis {
	analyzer := newAnalyzer(route.Line, route.SegmentStreet, checkpoints, rules)
	analyzer.isSignal = signalPositions(route)
	for _, sample := range samples {
		analyzer.Add(sample)
	}
	report := analyzer.Report(finished)
	return TripAnalysis{Report: report, DistancesM: analyzer.distancesM}
}

type TripAnalysis struct {
	Report     tripmodel.Report
	DistancesM []float64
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
		a.progressM = append(a.progressM, math.NaN())
		a.distancesM = append(a.distancesM, 0)
		return
	}

	east, north := courseOf(raw)
	a.progress.observe(position, sample.At)
	match := a.progress.match(position, east, north)
	rawMatch := match
	if position != raw.Position {
		rawMatch = a.progress.match(raw.Position, east, north)
	}
	a.distancesM = append(a.distancesM, rawMatch.distance)
	if match.distance <= a.rules.ThresholdM {
		a.backOnRoute(match, index)
		return
	}
	// Smoothing cannot spread one odd observation into corroborating observations.
	if position != raw.Position && rawMatch.distance <= a.rules.ThresholdM {
		a.backOnRoute(rawMatch, index)
		return
	}
	a.progressM = append(a.progressM, math.NaN())
	a.progress.stray()
	if a.active.StartIndex >= 0 {
		previous := a.observed[index-1]
		gap := sample.At.Sub(previous.At)
		if gap > MaxSampleGap {
			a.endDeviationWithoutReturn()
		} else if previous.Position != position {
			// Fill short gaps at the nominal cadence. Interpolated positions
			// can break continuity but cannot start or extend an event on their own.
			for elapsed := tripmodel.SampleInterval; elapsed < gap; elapsed += tripmodel.SampleInterval {
				point := geo.Lerp(previous.Position, position, float64(elapsed)/float64(gap))
				if a.progress.match(point, 0, 0).distance <= a.rules.ThresholdM {
					a.endDeviationWithoutReturn()
					break
				}
			}
		}
	}
	planned := a.plannedPosition(match, index)
	if a.active.StartIndex < 0 {
		a.active.StartIndex = index
		a.active.PlannedStart = planned
		a.active.LeftRoute = a.onRoute
	}
	a.active.EndIndex = index
	a.active.PlannedEnd = planned
	a.active.DurationSeconds = int(sample.At.Sub(a.observed[a.active.StartIndex].At).Seconds())
	if match.distance > a.active.MaxDistanceM {
		a.active.MaxDistanceM = match.distance
		a.active.PlannedPeak = planned
		a.active.Street = ""
		if match.segment >= 0 && match.segment < len(a.streets) {
			a.active.Street = a.streets[match.segment]
		}
	}
}

func courseOf(sample tripmodel.Sample) (east, north float64) {
	if sample.SpeedKMH > 3 && !math.IsNaN(sample.Bearing) && !math.IsInf(sample.Bearing, 0) {
		east, north = math.Sincos(sample.Bearing * (math.Pi / 180))
	}
	return east, north
}

func (a *Analyzer) plannedPosition(match routeMatch, index int) *tripmodel.PlannedRoutePosition {
	planned := &tripmodel.PlannedRoutePosition{Position: a.path.Points[0], SegmentIndex: match.segment, SampleIndex: index}
	if match.segment >= 0 {
		segment := match.segment
		planned.Position = geo.Lerp(a.path.Points[segment], a.path.Points[segment+1], match.fraction)
		planned.DistanceM = a.path.Cum[segment] + match.fraction*(a.path.Cum[segment+1]-a.path.Cum[segment])
	}
	return planned
}

func (a *Analyzer) backOnRoute(match routeMatch, index int) {
	a.progress.confirm(match)
	a.progressM = append(a.progressM, match.progress)
	planned := a.plannedPosition(match, index)
	if a.active.StartIndex >= 0 {
		a.active.ReturnedToRoute = planned
	}
	a.endDeviation()
	a.onRoute = planned
}

func (a *Analyzer) endDeviationWithoutReturn() {
	a.endDeviation()
	a.onRoute = nil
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
