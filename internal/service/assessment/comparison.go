package assessment

import "time"

const (
	EarlyArrivalKind = "early_arrival"
	LateArrivalKind  = "late_arrival"
	MissedStopKind   = "missed_stop"

	ScheduleMatchTolerance = 10 * time.Second
)

type TripEvent struct {
	TripID string `json:"tripId"`
	Event
}

type EventMatch struct {
	Detected TripEvent `json:"detected"`
	Label    TripEvent `json:"label"`
}

// ScheduleTolerances defines the allowed offsets from a planned arrival.
type ScheduleTolerances struct {
	EarlySeconds int `json:"earlySeconds"`
	LateSeconds  int `json:"lateSeconds"`
}

// ReferenceLabelRules records the scheduling rule of the label generator.
// The preset shifts arrivals directly instead of classifying them by tolerance.
type ReferenceLabelRules struct {
	Schedule               *ScheduleTolerances `json:"schedule,omitempty"`
	PresetLateShiftSeconds int                 `json:"presetLateShiftSeconds,omitempty"`
}

type Comparison struct {
	Kinds                         []string             `json:"kinds"`
	Matches                       []EventMatch         `json:"matches"`
	Missed                        []TripEvent          `json:"missed"`
	FalsePositives                []TripEvent          `json:"falsePositives"`
	Reference                     *ReferenceLabelRules `json:"reference,omitempty"`
	ScheduleMatchToleranceSeconds *int                 `json:"scheduleMatchToleranceSeconds,omitempty"`
}

// CompareEvents finds the maximum number of one-to-one pairs. Candidates
// with the same trip and kind are visited in input order.
func CompareEvents(detected, labels []TripEvent) Comparison {
	scheduleMatchSeconds := int(ScheduleMatchTolerance / time.Second)
	result := Comparison{
		Kinds:                         []string{deviationKind, EarlyArrivalKind, LateArrivalKind, MissedStopKind},
		Matches:                       []EventMatch{},
		Missed:                        []TripEvent{},
		FalsePositives:                []TripEvent{},
		ScheduleMatchToleranceSeconds: &scheduleMatchSeconds,
	}
	type eventKey struct {
		tripID string
		kind   string
	}
	candidates := make(map[eventKey][]int)
	owners := make([]int, len(labels))
	for j, label := range labels {
		owners[j] = -1
		if scoredKind(label.Kind) {
			key := eventKey{label.TripID, label.Kind}
			candidates[key] = append(candidates[key], j)
		}
	}
	seen := make([]int, len(labels))
	var assign func(int, []int, int) bool
	assign = func(i int, group []int, attempt int) bool {
		event := detected[i]
		for _, j := range group {
			if seen[j] == attempt || !matchesEvent(event.Event, labels[j].Event) {
				continue
			}
			seen[j] = attempt
			if owners[j] < 0 || assign(owners[j], group, attempt) {
				owners[j] = i
				return true
			}
		}
		return false
	}
	for i, event := range detected {
		if scoredKind(event.Kind) && !assign(i, candidates[eventKey{event.TripID, event.Kind}], i+1) {
			result.FalsePositives = append(result.FalsePositives, event)
		}
	}
	for j, label := range labels {
		switch {
		case owners[j] >= 0:
			result.Matches = append(result.Matches, EventMatch{Detected: detected[owners[j]], Label: label})
		case scoredKind(label.Kind):
			result.Missed = append(result.Missed, label)
		}
	}
	return result
}

func scoredKind(kind string) bool {
	switch kind {
	case deviationKind, EarlyArrivalKind, LateArrivalKind, MissedStopKind:
		return true
	default:
		return false
	}
}

func matchesEvent(event, label Event) bool {
	tolerance := time.Duration(0)
	if event.Kind != deviationKind {
		if event.StopIndex != nil && label.StopIndex != nil {
			return *event.StopIndex == *label.StopIndex
		}
		tolerance = ScheduleMatchTolerance
	}
	if event.From.IsZero() || label.From.IsZero() || event.To.Before(event.From) || label.To.Before(label.From) {
		return false
	}
	return label.From.Sub(event.To) <= tolerance && event.From.Sub(label.To) <= tolerance
}

// CompareTrip compares a finished report with independent labels. Samples must
// be the full track used to produce the report, in the same order.
func CompareTrip(tripID string, report Report, samples []Sample, labels []Event) Comparison {
	detected := make([]TripEvent, 0, len(report.Deviations))
	for _, deviation := range report.Deviations {
		detected = append(detected, TripEvent{TripID: tripID, Event: Event{
			Kind: deviationKind, From: samples[deviation.StartIndex].At, To: samples[deviation.EndIndex].At,
		}})
	}
	for i, stop := range report.Stops {
		var event Event
		switch stop.Status {
		case "early":
			event = Event{Kind: EarlyArrivalKind, From: *stop.Actual, To: *stop.Actual}
		case "late":
			event = Event{Kind: LateArrivalKind, From: *stop.Actual, To: *stop.Actual}
		case "missed":
			event = Event{Kind: MissedStopKind, From: stop.Planned, To: stop.Planned}
		default:
			continue
		}
		event.StopIndex = &i
		detected = append(detected, TripEvent{TripID: tripID, Event: event})
	}
	reference := make([]TripEvent, 0, len(labels))
	for _, label := range labels {
		reference = append(reference, TripEvent{TripID: tripID, Event: label})
	}
	return CompareEvents(detected, reference)
}
