package assessment

type TripEvent struct {
	TripID string `json:"tripId"`
	Event
}

type EventMatch struct {
	Detected TripEvent `json:"detected"`
	Label    TripEvent `json:"label"`
}

type Comparison struct {
	Kinds          []string     `json:"kinds"`
	Matches        []EventMatch `json:"matches"`
	Missed         []TripEvent  `json:"missed"`
	FalsePositives []TripEvent  `json:"falsePositives"`
}

// compareDeviations scores only route deviations. A pair is eligible when both
// trip IDs and kinds agree and the closed intervals overlap. Augmenting paths
// maximize the number of pairs, with candidates visited in input order.
func compareDeviations(detected, labels []TripEvent) Comparison {
	result := Comparison{
		Kinds: []string{deviationKind}, Matches: []EventMatch{},
		Missed: []TripEvent{}, FalsePositives: []TripEvent{},
	}
	owners := make([]int, len(labels))
	for i := range owners {
		owners[i] = -1
	}
	var assign func(int, []bool) bool
	assign = func(i int, seen []bool) bool {
		event := detected[i]
		for j, label := range labels {
			if seen[j] || event.TripID != label.TripID || event.Kind != label.Kind ||
				event.To.Before(label.From) || label.To.Before(event.From) {
				continue
			}
			seen[j] = true
			if owners[j] < 0 || assign(owners[j], seen) {
				owners[j] = i
				return true
			}
		}
		return false
	}
	for i, event := range detected {
		if event.Kind == deviationKind && !assign(i, make([]bool, len(labels))) {
			result.FalsePositives = append(result.FalsePositives, event)
		}
	}
	for j, label := range labels {
		switch {
		case owners[j] >= 0:
			result.Matches = append(result.Matches, EventMatch{Detected: detected[owners[j]], Label: label})
		case label.Kind == deviationKind:
			result.Missed = append(result.Missed, label)
		}
	}
	return result
}
