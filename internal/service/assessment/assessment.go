// Package assessment compares time-ordered GPS observations with planned trips.
package assessment

import (
	"fmt"
	"math"
	"time"

	"surgut-transit/pkg/geo"
)

const (
	DemoThresholdM    = 100
	SampleInterval    = 5 * time.Second
	MaxSampleGap      = 3 * SampleInterval
	stopRadiusM       = 45
	stationaryRadiusM = 5
)

type Sample struct {
	At       time.Time `json:"at"`
	Position geo.Point `json:"position"`
	SpeedKMH float64   `json:"speedKmh"`
	Bearing  float64   `json:"bearing"`
}

type Checkpoint struct {
	Name     string    `json:"name"`
	Position geo.Point `json:"position"`
	Planned  time.Time `json:"planned"`
}

type StopResult struct {
	Checkpoint
	Actual       *time.Time `json:"actual,omitempty"`
	DeltaSeconds int        `json:"deltaSeconds"`
	Status       string     `json:"status"`
}

// PlannedRoutePosition is the projection of a detection sample onto the plan.
type PlannedRoutePosition struct {
	Position     geo.Point `json:"position"`
	DistanceM    float64   `json:"distanceM"`    // meters from the beginning of the planned line
	SegmentIndex int       `json:"segmentIndex"` // zero-based index of the first vertex, -1 for a one-point line
	SampleIndex  int       `json:"sampleIndex"`  // index into the raw observations
}

type Deviation struct {
	StartIndex      int                   `json:"startIndex"`
	EndIndex        int                   `json:"endIndex"`
	DurationSeconds int                   `json:"durationSeconds"`
	MaxDistanceM    float64               `json:"maxDistanceM"`
	Street          string                `json:"street,omitempty"`
	PlannedStart    *PlannedRoutePosition `json:"plannedStart,omitempty"`
	PlannedEnd      *PlannedRoutePosition `json:"plannedEnd,omitempty"`
	PlannedPeak     *PlannedRoutePosition `json:"plannedPeak,omitempty"`
}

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

func (r Rules) Validate() error {
	if math.IsNaN(r.ThresholdM) || math.IsInf(r.ThresholdM, 0) || r.ThresholdM < 0 {
		return fmt.Errorf("threshold must be finite and nonnegative")
	}
	const maxSeconds = math.MaxInt64 / int64(time.Second)
	for _, limit := range []struct {
		name    string
		seconds int
	}{
		{"minimum deviation duration", r.MinDeviationSeconds},
		{"early tolerance", r.EarlySeconds},
		{"late tolerance", r.LateSeconds},
	} {
		if limit.seconds < 0 || int64(limit.seconds) > maxSeconds {
			return fmt.Errorf("%s must be between 0 and %d seconds", limit.name, maxSeconds)
		}
	}
	if math.IsNaN(r.MinStopFraction) || r.MinStopFraction < 0 || r.MinStopFraction > 1 {
		return fmt.Errorf("minimum stop fraction must be between 0 and 1")
	}
	return nil
}

// Gap records a break in the GPS signal. Its indices are the raw observations
// immediately before and after the gap.
type Gap struct {
	BeforeIndex int       `json:"beforeIndex"`
	AfterIndex  int       `json:"afterIndex"`
	From        time.Time `json:"from"`
	To          time.Time `json:"to"`
}

type Report struct {
	Passed              bool         `json:"passed"`
	Stops               []StopResult `json:"stops"`
	Visited             int          `json:"visited"`
	Deviations          []Deviation  `json:"deviations"`
	Gaps                []Gap        `json:"gaps"`
	ThresholdM          float64      `json:"thresholdM"`
	MinDeviationSeconds int          `json:"minDeviationSeconds"`
	EarlySeconds        int          `json:"earlySeconds"`
	LateSeconds         int          `json:"lateSeconds"`
	MinStopFraction     float64      `json:"minStopFraction"`
	SignalWait          *SignalWait  `json:"signalWait,omitempty"`
}

// Analyze preserves the single-trip entry point with the default rules and a
// caller-supplied threshold. Invalid thresholds fall back to the default.
func Analyze(path geo.Polyline, streets []string, checkpoints []Checkpoint, samples []Sample, threshold float64) Report {
	rules := DefaultRules()
	if threshold >= 0 && !math.IsInf(threshold, 0) {
		rules.ThresholdM = threshold
	}
	return analyze(path, streets, checkpoints, samples, rules)
}

func AnalyzeWithRules(path geo.Polyline, streets []string, checkpoints []Checkpoint, samples []Sample, rules Rules) (Report, error) {
	if err := rules.Validate(); err != nil {
		return Report{}, err
	}
	return analyze(path, streets, checkpoints, samples, rules), nil
}

func analyze(path geo.Polyline, streets []string, checkpoints []Checkpoint, samples []Sample, rules Rules) Report {
	analyzer := newAnalyzer(path, streets, checkpoints, rules)
	for _, sample := range samples {
		analyzer.Add(sample)
	}
	return analyzer.Report(true)
}

func (a *Analyzer) buildReport(finished bool) Report {
	report := Report{
		Stops: make([]StopResult, 0, len(a.checkpoints)), Deviations: append([]Deviation{}, a.deviations...),
		Gaps:       append([]Gap{}, a.gaps...),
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
		result := StopResult{Checkpoint: stop, Status: "missed"}
		index, next := firstArrival(a.observed, cursor, stop.Position, a.isSignal)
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
func firstArrival(samples []Sample, from int, stop geo.Point, isSignal func(geo.Point) bool) (index, next int) {
	best, bestDistance := -1, math.Inf(1)
	for i := from; i < len(samples); i++ {
		p := samples[i]
		if best >= 0 && (p.At.Sub(samples[i-1].At) > MaxSampleGap ||
			geo.Distance(samples[i-1].Position, p.Position) > stationaryRadiusM) {
			return best, i
		}
		distance := geo.Distance(p.Position, stop)
		// A stop can share the signal's coordinates.
		if distance <= stopRadiusM && p.SpeedKMH <= 3 &&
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
