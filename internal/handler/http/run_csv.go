package http

import (
	"encoding/csv"
	"encoding/json"
	"io"
	"strconv"
	"time"

	"surgut-transit/internal/service/assessment"
)

func writeRunCSV(w io.Writer, run assessment.Run) error {
	out := csv.NewWriter(w)
	out.UseCRLF = true
	if err := out.Write([]string{
		"run_id", "simulation_started_at", "simulation_finished_at", "completed_at", "trip_count",
		"trip_id", "vehicle_id", "route_id", "route_number", "scenario", "planned_at",
		"passed", "sample_count", "stop_count", "visited_count", "deviation_count", "match_count", "missed_count", "false_positive_count",
		"plan_json", "samples_json", "report_json", "injected_json", "comparison_json",
	}); err != nil {
		return err
	}

	for _, trip := range run.Trips {
		plan := trip.Plan
		report := trip.Report
		comparison := trip.Comparison
		row := []string{
			run.ID, run.SimulationStartedAt.Format(time.RFC3339Nano), run.SimulationFinishedAt.Format(time.RFC3339Nano),
			run.CompletedAt.Format(time.RFC3339Nano), strconv.Itoa(run.TripCount),
			plan.ID, plan.VehicleID, plan.RouteID, plan.RouteNumber, plan.Scenario, plan.PlannedAt.Format(time.RFC3339Nano),
			strconv.FormatBool(report.Passed), strconv.Itoa(len(trip.Samples)), strconv.Itoa(len(report.Stops)),
			strconv.Itoa(report.Visited), strconv.Itoa(len(report.Deviations)), strconv.Itoa(len(comparison.Matches)),
			strconv.Itoa(len(comparison.Missed)), strconv.Itoa(len(comparison.FalsePositives)),
		}
		for _, value := range []any{plan, trip.Samples, report, trip.Injected, comparison} {
			data, err := json.Marshal(value)
			if err != nil {
				return err
			}
			row = append(row, string(data))
		}
		if err := out.Write(row); err != nil {
			return err
		}
	}
	out.Flush()
	return out.Error()
}
