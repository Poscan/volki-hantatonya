// Package assessment compares time-ordered GPS observations with one planned trip.
package assessment

import (
	"math"
	"time"

	"surgut-transit/pkg/geo"
)

const (
	SampleInterval = 5 * time.Second
	MaxSampleGap   = 3 * SampleInterval
	minDeviation   = 2 * SampleInterval
	stopRadiusM    = 45
	earlySeconds   = 30
	lateSeconds    = 60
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
	report := Report{
		Stops: make([]StopResult, 0, len(checkpoints)), Deviations: []Deviation{},
		ThresholdM: threshold, EarlySeconds: earlySeconds, LateSeconds: lateSeconds,
	}
	active := Deviation{StartIndex: -1}
	finish := func() {
		if active.StartIndex >= 0 && active.DurationSeconds >= int(minDeviation.Seconds()) {
			report.Deviations = append(report.Deviations, active)
		}
		active = Deviation{StartIndex: -1}
	}
	for i, sample := range samples {
		if i > 0 && sample.At.Sub(samples[i-1].At) > MaxSampleGap {
			finish()
		}
		distance, segment := nearest(path.Points, sample.Position)
		if distance <= threshold {
			finish()
			continue
		}
		if active.StartIndex < 0 {
			active.StartIndex = i
		}
		active.EndIndex = i
		active.DurationSeconds = int(sample.At.Sub(samples[active.StartIndex].At).Seconds())
		if distance > active.MaxDistanceM {
			active.MaxDistanceM = distance
			if segment < len(streets) {
				active.Street = streets[segment]
			}
		}
	}
	finish()

	report.Passed = len(samples) > 0 && len(checkpoints) > 0 && len(report.Deviations) == 0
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
		if best >= 0 && p.At.Sub(samples[i-1].At) > MaxSampleGap {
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
