// Package assessment compares time-ordered GPS observations with planned trips.
package assessment

import (
	"math"
	"time"

	tripmodel "surgut-transit/internal/model/trip"

	"surgut-transit/pkg/geo"
)

const (
	DemoThresholdM    = 100
	MaxSampleGap      = 3 * tripmodel.SampleInterval
	stopRadiusM       = 45
	stationaryRadiusM = 5
	stopProgressM     = 75
)

// Rules controls the final trip verdict. Time limits are whole seconds.
type Rules struct {
	ThresholdM          float64
	MinDeviationSeconds int
	EarlySeconds        int
	LateSeconds         int
	MinStopFraction     float64
}

func DefaultRules() Rules {
	return Rules{
		ThresholdM: DemoThresholdM, MinDeviationSeconds: 10,
		EarlySeconds: 30, LateSeconds: 60, MinStopFraction: 1,
	}
}

func (a *Analyzer) buildReport(finished bool) tripmodel.Report {
	report := tripmodel.Report{
		Stops: make([]tripmodel.StopResult, 0, len(a.checkpoints)), Deviations: append([]tripmodel.Deviation{}, a.deviations...),
		Gaps:       append([]tripmodel.Gap{}, a.gaps...),
		ThresholdM: a.rules.ThresholdM, MinDeviationSeconds: a.rules.MinDeviationSeconds,
		EarlySeconds: a.rules.EarlySeconds, LateSeconds: a.rules.LateSeconds, MinStopFraction: a.rules.MinStopFraction,
	}
	if a.confirmedDeviation() {
		report.Deviations = append(report.Deviations, a.active)
	}
	report.Passed = finished && len(a.path.Points) > 0 && len(a.observed) > 0 &&
		len(a.checkpoints) > 0 && len(report.Deviations) == 0
	early := time.Duration(a.rules.EarlySeconds) * time.Second
	late := time.Duration(a.rules.LateSeconds) * time.Second
	cursor := 0
	for _, stop := range a.checkpoints {
		result := tripmodel.StopResult{Checkpoint: stop, Status: "missed"}
		index, next := firstArrival(a.observed, a.progressM, cursor, stop, a.isSignal)
		if index >= 0 {
			cursor = next
			report.Visited++
			actual := a.observed[index].At
			result.Actual = &actual
			delta := actual.Sub(stop.Planned)
			result.DeltaSeconds = int(delta.Seconds())
			switch {
			case delta < -early:
				result.Status = "early"
			case delta > late:
				result.Status = "late"
			default:
				result.Status = "on_time"
			}
		} else if !finished {
			result.Status = "pending"
		}
		if result.Status == "early" || result.Status == "late" {
			report.Passed = false
		}
		report.Stops = append(report.Stops, result)
	}
	if len(a.checkpoints) > 0 && float64(report.Visited)/float64(len(a.checkpoints)) < a.rules.MinStopFraction {
		report.Passed = false
	}
	return report
}

// The first low-speed encounter is measured in stop order. The closest
// observation in that encounter avoids counting a nearby approach as arrival.
func firstArrival(samples []tripmodel.Sample, progressM []float64, from int, checkpoint tripmodel.Checkpoint, isSignal func(geo.Point) bool) (index, next int) {
	stop := checkpoint.Position
	best, bestDistance := -1, math.Inf(1)
	for i := from; i < len(samples); i++ {
		p := samples[i]
		if best >= 0 && (p.At.Sub(samples[i-1].At) > MaxSampleGap ||
			geo.Distance(samples[i-1].Position, p.Position) > stationaryRadiusM) {
			return best, i
		}
		distance := geo.Distance(p.Position, stop)
		// A stop can share the signal's coordinates.
		if distance <= stopRadiusM && p.SpeedKMH <= 3 && isNearStopProgress(progressM, i, checkpoint) &&
			(distance <= 0.01 || isSignal == nil || !isSignal(p.Position)) {
			if distance < bestDistance {
				best, bestDistance = i, distance
			}
		} else if best >= 0 {
			return best, i
		}
	}
	return best, len(samples)
}

func isNearStopProgress(progressM []float64, index int, checkpoint tripmodel.Checkpoint) bool {
	if index >= len(progressM) {
		return false
	}
	return math.Abs(progressM[index]-checkpoint.DistanceM) <= stopProgressM
}

// DistanceToRoute measures the raw position against a nonempty planned line.
func DistanceToRoute(points []geo.Point, position geo.Point) float64 {
	distance, _ := nearest(points, position)
	return distance
}

func nearest(points []geo.Point, position geo.Point) (float64, int) {
	distance, segment, _ := nearestProjection(points, position, 0, 0)
	return distance, max(0, segment)
}

// nearestProjection uses the detector's local metric plane. On coincident
// legs, favor the direction matching the GPS course if it is available.
func nearestProjection(points []geo.Point, position geo.Point, east, north float64) (distance float64, segment int, fraction float64) {
	if len(points) == 1 {
		return geo.Distance(points[0], position), -1, 0
	}
	const metersPerDegree = 111195.08
	const tieSquaredM = 1e-6
	lonScale := metersPerDegree * math.Cos(position.Lat*math.Pi/180)
	bestSquared, chosenSquared, alignment := math.Inf(1), math.Inf(1), math.Inf(-1)
	for i := 1; i < len(points); i++ {
		ax := (points[i-1].Lon - position.Lon) * lonScale
		ay := (points[i-1].Lat - position.Lat) * metersPerDegree
		dx := (points[i].Lon - points[i-1].Lon) * lonScale
		dy := (points[i].Lat - points[i-1].Lat) * metersPerDegree
		t, length := 0.0, dx*dx+dy*dy
		if length > 0 {
			t = math.Max(0, math.Min(1, -(ax*dx+ay*dy)/length))
		}
		x, y := ax+t*dx, ay+t*dy
		candidate := x*x + y*y
		if candidate < bestSquared {
			bestSquared = candidate
		}
		if !(candidate <= bestSquared+tieSquaredM) {
			continue
		}
		course := math.Inf(-1)
		if length > 0 && (east != 0 || north != 0) {
			course = (dx*east + dy*north) / math.Sqrt(length)
		}
		if chosenSquared > bestSquared+tieSquaredM || course > alignment ||
			(course == alignment && candidate < chosenSquared) {
			chosenSquared, alignment, segment, fraction = candidate, course, i-1, t
		}
	}
	return math.Sqrt(bestSquared), segment, fraction
}
