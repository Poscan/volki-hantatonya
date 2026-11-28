package routes

import (
	"cmp"
	"math"
	"slices"

	"surgut-transit/internal/model"
	"surgut-transit/internal/roadnet"
	"surgut-transit/internal/trafficsignal"
	"surgut-transit/pkg/geo"
	"surgut-transit/pkg/osm"
)

type signalApproach struct {
	id      int64
	bearing float64
}

type SignalMatcher struct {
	edges map[[2]geo.Point][]int64
	at    map[geo.Point][]signalApproach
}

// NewSignalMatcher records the drivable incoming edges for each signal.
func NewSignalMatcher(graph *roadnet.Graph, signals []osm.Node) *SignalMatcher {
	m := &SignalMatcher{edges: make(map[[2]geo.Point][]int64), at: make(map[geo.Point][]signalApproach)}
	if len(signals) == 0 {
		return m
	}

	byID := make(map[int64]osm.Node, len(signals))
	for _, signal := range signals {
		byID[signal.ID] = signal
	}
	for from, edges := range graph.Out {
		for _, edge := range edges {
			signal, ok := byID[graph.OSMIDs[edge.To]]
			if !ok || (signal.SignalDirection == "forward" && !edge.Forward) ||
				(signal.SignalDirection == "backward" && edge.Forward) {
				continue
			}
			a, b := graph.Points[from], graph.Points[edge.To]
			key := [2]geo.Point{a, b}
			m.edges[key] = append(m.edges[key], signal.ID)
			m.at[b] = append(m.at[b], signalApproach{id: signal.ID, bearing: geo.Bearing(a, b)})
		}
	}
	return m
}

// Match uses exact incoming edges for graph routes and a narrow, direction-aware
// projection for imported routes whose coordinates need not follow graph nodes.
func (m *SignalMatcher) Match(route *model.Route, imported bool) {
	type pass struct {
		distance float64
		id       int64
	}
	route.Signals = nil
	if len(m.edges) == 0 || route.Length() <= 0 {
		return
	}
	const maxOffsetM = 5
	const maxBearingDiff = 35
	var passes []pass
	for i := 1; i < len(route.Line.Points); i++ {
		a, b := route.Line.Points[i-1], route.Line.Points[i]
		distance := route.Line.Cum[i]
		for _, id := range m.edges[[2]geo.Point{a, b}] {
			passes = append(passes, pass{distance, id})
		}
		if !imported || a == b {
			continue
		}

		box := lineBBox(route.Line.Points[i-1:i+1], maxOffsetM)
		for point, approaches := range m.at {
			if !box.Contains(point) {
				continue
			}
			t, offset, _ := toSegment(a, b, point)
			if offset > maxOffsetM || t == 0 {
				continue
			}
			heading := geo.Bearing(a, b)
			// A clamped projection beyond the end is not a crossing.
			if t == 1 && b != point && bearingDifference(heading, geo.Bearing(b, point)) < 90 {
				continue
			}
			for _, approach := range approaches {
				if bearingDifference(heading, approach.bearing) <= maxBearingDiff {
					d := route.Line.Cum[i-1] + t*(distance-route.Line.Cum[i-1])
					passes = append(passes, pass{d, approach.id})
				}
			}
		}
	}

	for i := range passes {
		if passes[i].distance == route.Length() {
			passes[i].distance = 0
		}
	}
	slices.SortFunc(passes, func(a, b pass) int {
		if a.distance != b.distance {
			return cmp.Compare(a.distance, b.distance)
		}
		return cmp.Compare(a.id, b.id)
	})
	for _, p := range passes {
		if n := len(route.Signals); n == 0 || route.Signals[n-1].Distance != p.distance {
			route.Signals = append(route.Signals, model.SignalPass{Distance: p.distance, Offset: trafficsignal.Offset(p.id)})
		}
	}
}

func bearingDifference(a, b float64) float64 {
	return math.Abs(math.Mod(a-b+540, 360) - 180)
}
