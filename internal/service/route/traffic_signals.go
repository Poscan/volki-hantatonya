package route

import (
	"cmp"
	"math"
	"slices"

	"surgut-transit/internal/algo/roadnet"
	"surgut-transit/internal/algo/trafficsignal"
	"surgut-transit/internal/client/osm"
	routemodel "surgut-transit/internal/model/route"
	"surgut-transit/pkg/geo"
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
func (m *SignalMatcher) Match(route *routemodel.Route, imported bool) {
	route.Signals = m.matchLine(route.Line, imported, nil)
}

// MatchDetour uses the directed road edges, including the first edge when
// the detour starts partway along it. A crossing at the end retains its distance.
func (m *SignalMatcher) MatchDetour(line geo.Polyline, firstEdgeFrom geo.Point) []routemodel.SignalPass {
	return m.matchLine(line, false, &firstEdgeFrom)
}

func (m *SignalMatcher) matchLine(line geo.Polyline, project bool, detourFrom *geo.Point) []routemodel.SignalPass {
	type pass struct {
		distance float64
		id       int64
	}
	if len(m.edges) == 0 || line.Length() <= 0 {
		return nil
	}
	const maxOffsetM = 5
	const maxBearingDiff = 35
	var passes []pass
	for i := 1; i < len(line.Points); i++ {
		a, b := line.Points[i-1], line.Points[i]
		distance := line.Cum[i]
		incoming := a
		if i == 1 && detourFrom != nil {
			incoming = *detourFrom
		}
		for _, id := range m.edges[[2]geo.Point{incoming, b}] {
			passes = append(passes, pass{distance, id})
		}
		if !project || a == b {
			continue
		}

		box := geo.LineBBox(line.Points[i-1:i+1], maxOffsetM)
		for point, approaches := range m.at {
			if !box.Contains(point) {
				continue
			}
			t, offset, _ := geo.ProjectToSegment(a, b, point)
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
					d := line.Cum[i-1] + t*(distance-line.Cum[i-1])
					passes = append(passes, pass{d, approach.id})
				}
			}
		}
	}

	for i := range passes {
		if detourFrom == nil && passes[i].distance == line.Length() {
			passes[i].distance = 0
		}
	}
	slices.SortFunc(passes, func(a, b pass) int {
		if a.distance != b.distance {
			return cmp.Compare(a.distance, b.distance)
		}
		return cmp.Compare(a.id, b.id)
	})
	var matched []routemodel.SignalPass
	for _, p := range passes {
		if n := len(matched); n == 0 || matched[n-1].Distance != p.distance {
			matched = append(matched, routemodel.SignalPass{Distance: p.distance, Offset: trafficsignal.Offset(p.id)})
		}
	}
	return matched
}

// ApproachOffset returns the phase offset at the end of a directed edge.
func (m *SignalMatcher) ApproachOffset(from, to geo.Point) (int, bool) {
	if m == nil {
		return 0, false
	}
	ids := m.edges[[2]geo.Point{from, to}]
	if len(ids) == 0 {
		return 0, false
	}
	return trafficsignal.Offset(slices.Min(ids)), true
}

// IsSignal reports a known signal on a drivable incoming approach.
func (m *SignalMatcher) IsSignal(point geo.Point) bool {
	return len(m.at[point]) > 0
}

func bearingDifference(a, b float64) float64 {
	return math.Abs(math.Mod(a-b+540, 360) - 180)
}
