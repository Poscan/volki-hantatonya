package assessment

import "time"

type RunSummary struct {
	ID                   string    `json:"id"`
	SimulationStartedAt  time.Time `json:"simulationStartedAt"`
	SimulationFinishedAt time.Time `json:"simulationFinishedAt"`
	CompletedAt          time.Time `json:"completedAt"`
	TripCount            int       `json:"tripCount"`
}

type Run struct {
	RunSummary
	Trips []RunTrip `json:"trips"`
}

type RunTrip struct {
	Plan       TripPlan    `json:"plan"`
	Samples    []Sample    `json:"samples"`
	Report     Report      `json:"report"`
	Injected   []Event     `json:"injected"`
	Comparison *Comparison `json:"comparison"`
}

// Archive adapts the completed fleet result for persistent run history.
func (f FleetResult) Archive(startedAt, finishedAt, recordedAt time.Time) Run {
	run := Run{
		RunSummary: RunSummary{
			ID: f.RunID, SimulationStartedAt: startedAt,
			SimulationFinishedAt: finishedAt, CompletedAt: recordedAt.UTC(), TripCount: len(f.Trips),
		},
		Trips: make([]RunTrip, 0, len(f.Trips)),
	}
	for i, trip := range f.Trips {
		labels := trip.Injected
		if labels == nil {
			labels = []Event{}
		}
		run.Trips = append(run.Trips, RunTrip{
			Plan: f.Plans[i], Samples: trip.Samples, Report: trip.Report, Injected: labels, Comparison: trip.Comparison,
		})
	}
	return run
}
