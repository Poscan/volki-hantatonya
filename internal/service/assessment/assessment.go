// Package assessment compares time-ordered GPS observations with planned trips.
package assessment

import (
	"math"
	"time"

	"surgut-transit/pkg/geo"
)

const (
	SampleInterval    = 5 * time.Second
	MaxSampleGap      = 3 * SampleInterval
	minDeviation      = 2 * SampleInterval
	stopRadiusM       = 45
	stationaryRadiusM = 5
	earlySeconds      = 30
	lateSeconds       = 60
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

type Deviation struct {
	StartIndex      int     `json:"startIndex"`
	EndIndex        int     `json:"endIndex"`
	DurationSeconds int     `json:"durationSeconds"`
	MaxDistanceM    float64 `json:"maxDistanceM"`
	Street          string  `json:"street,omitempty"`
}

type Report struct {
	Passed       bool         `json:"passed"`
	Stops        []StopResult `json:"stops"`
	Visited      int          `json:"visited"`
	Deviations   []Deviation  `json:"deviations"`
	ThresholdM   float64      `json:"thresholdM"`
	EarlySeconds int          `json:"earlySeconds"`
	LateSeconds  int          `json:"lateSeconds"`
}

func Analyze(path geo.Polyline, streets []string, checkpoints []Checkpoint, samples []Sample, threshold float64) Report {
	tracker := newDeviationTracker(path, streets, threshold)
	for _, sample := range samples {
		tracker.add(sample)
	}
	return buildReport(checkpoints, samples, tracker.deviations(), threshold, true)
}

type deviationTracker struct {
	path      geo.Polyline
	streets   []string
	threshold float64
	completed []Deviation
	active    Deviation
	start     time.Time
	previous  time.Time
	nextIndex int
}

func newDeviationTracker(path geo.Polyline, streets []string, threshold float64) deviationTracker {
	return deviationTracker{path: path, streets: streets, threshold: threshold, active: Deviation{StartIndex: -1}}
}

func (t *deviationTracker) finish() {
	if t.active.StartIndex >= 0 && t.active.DurationSeconds >= int(minDeviation.Seconds()) {
		t.completed = append(t.completed, t.active)
	}
	t.active = Deviation{StartIndex: -1}
}

func (t *deviationTracker) add(sample Sample) {
	i := t.nextIndex
	t.nextIndex++
	if i > 0 && sample.At.Sub(t.previous) > MaxSampleGap {
		t.finish()
	}
	t.previous = sample.At
	distance, segment := nearest(t.path.Points, sample.Position)
	if distance <= t.threshold {
		t.finish()
		return
	}
	if t.active.StartIndex < 0 {
		t.active.StartIndex = i
		t.start = sample.At
	}
	t.active.EndIndex = i
	t.active.DurationSeconds = int(sample.At.Sub(t.start).Seconds())
	if distance > t.active.MaxDistanceM {
		t.active.MaxDistanceM = distance
		if segment < len(t.streets) {
			t.active.Street = t.streets[segment]
		}
	}
}

func (t *deviationTracker) deviations() []Deviation {
	result := append([]Deviation{}, t.completed...)
	if t.active.StartIndex >= 0 && t.active.DurationSeconds >= int(minDeviation.Seconds()) {
		result = append(result, t.active)
	}
	return result
}

func buildReport(checkpoints []Checkpoint, samples []Sample, deviations []Deviation, threshold float64, finished bool) Report {
	report := Report{
		Stops: make([]StopResult, 0, len(checkpoints)), Deviations: deviations,
		ThresholdM: threshold, EarlySeconds: earlySeconds, LateSeconds: lateSeconds,
	}
	report.Passed = finished && len(samples) > 0 && len(checkpoints) > 0 && len(report.Deviations) == 0
	cursor := 0
	for _, stop := range checkpoints {
		result := StopResult{Checkpoint: stop, Status: "missed"}
		index, next := firstArrival(samples, cursor, stop.Position)
		if index >= 0 {
			cursor = next
			report.Visited++
			result.Actual = &samples[index].At
			result.DeltaSeconds = int(result.Actual.Sub(stop.Planned).Seconds())
			switch {
			case result.DeltaSeconds < -earlySeconds:
				result.Status = "early"
			case result.DeltaSeconds > lateSeconds:
				result.Status = "late"
			default:
				result.Status = "on_time"
			}
		} else if !finished {
			result.Status = "pending"
		}
		if result.Status != "on_time" {
			report.Passed = false
		}
		report.Stops = append(report.Stops, result)
	}
	return report
}

// The first low-speed encounter is measured in stop order. The closest
// observation in that encounter avoids counting a nearby approach as arrival.
func firstArrival(samples []Sample, from int, stop geo.Point) (index, next int) {
	best, bestDistance := -1, math.Inf(1)
	for i := from; i < len(samples); i++ {
		p := samples[i]
		if best >= 0 && (p.At.Sub(samples[i-1].At) > MaxSampleGap ||
			geo.Distance(samples[i-1].Position, p.Position) > stationaryRadiusM) {
			return best, i
		}
		distance := geo.Distance(p.Position, stop)
		if distance <= stopRadiusM && p.SpeedKMH <= 3 {
			if distance < bestDistance {
				best, bestDistance = i, distance
			}
		} else if best >= 0 {
			return best, i
		}
	}
	return best, len(samples)
}

// nearest projects onto every segment in a local metric plane.
func nearest(points []geo.Point, position geo.Point) (float64, int) {
	const metersPerDegree = 111195.08
	lonScale := metersPerDegree * math.Cos(position.Lat*math.Pi/180)
	squared, index := math.Inf(1), 0
	for i := 1; i < len(points); i++ {
		ax := (points[i-1].Lon - position.Lon) * lonScale
		ay := (points[i-1].Lat - position.Lat) * metersPerDegree
		dx := (points[i].Lon - points[i-1].Lon) * lonScale
		dy := (points[i].Lat - points[i-1].Lat) * metersPerDegree
		t := 0.0
		if length := dx*dx + dy*dy; length > 0 {
			t = math.Max(0, math.Min(1, -(ax*dx+ay*dy)/length))
		}
		x, y := ax+t*dx, ay+t*dy
		if candidate := x*x + y*y; candidate < squared {
			squared, index = candidate, i-1
		}
	}
	return math.Sqrt(squared), index
}
