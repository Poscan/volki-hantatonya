package assessment

import (
	"math"
	"time"

	"surgut-transit/pkg/geo"
)

const (
	metersPerDegree   = 111195.08
	maxBusSpeedMS     = 70 / 3.6
	windowSpeedMargin = 1.1
	travelMargin      = 1.2
	windowAheadM      = 50
	windowBehindM     = 30
	courseToleranceM  = 25
	ringSeamM         = 50
	legSpanM          = 100
)

type routeMatch struct {
	distance  float64
	segment   int
	fraction  float64
	progress  float64
	ambiguous bool
}

type routeCandidate struct {
	routeMatch
	course float64
	ahead  float64
}

type routeProgress struct {
	path       geo.Polyline
	known      bool
	anchor     float64
	anchorAt   time.Time
	straying   bool
	travelledM float64
	last       geo.Point
	lastAt     time.Time
	hasLast    bool
}

func (r *routeProgress) observe(position geo.Point, at time.Time) {
	if r.hasLast {
		r.travelledM += travelBetween(r.last, r.lastAt, position, at)
	}
	r.last, r.lastAt, r.hasLast = position, at, true
}

func travelBetween(from geo.Point, fromAt time.Time, to geo.Point, toAt time.Time) float64 {
	elapsed := toAt.Sub(fromAt)
	if elapsed > MaxSampleGap {
		return maxBusSpeedMS * windowSpeedMargin * elapsed.Seconds()
	}
	return geo.Distance(from, to)
}

func (r *routeProgress) match(position geo.Point, east, north float64) routeMatch {
	if len(r.path.Points) < 2 {
		return routeMatch{distance: DistanceToRoute(r.path.Points, position), segment: -1}
	}
	if !r.known {
		return r.firstMatch(position, east, north)
	}
	if match, ok := r.windowMatch(position, east, north); ok {
		return match
	}
	return r.nearAnchor(r.globalMatch(position, east, north))
}

func (r *routeProgress) confirm(match routeMatch) {
	if match.ambiguous {
		return
	}
	r.known = true
	r.anchor = match.progress
	r.anchorAt = r.lastAt
	r.straying = false
	r.travelledM = 0
}

func (r *routeProgress) stray() {
	r.straying = true
}

func (r *routeProgress) firstMatch(position geo.Point, east, north float64) routeMatch {
	candidates := r.allCandidates(position, east, north)
	match := pickCandidate(candidates, false)
	match.ambiguous = r.hasOtherLeg(eligibleCandidates(candidates), match)
	if match.progress > r.path.Length()-ringSeamM {
		match.progress -= r.path.Length()
	}
	return match
}

func (r *routeProgress) globalMatch(position geo.Point, east, north float64) routeMatch {
	return pickCandidate(r.allCandidates(position, east, north), false)
}

func (r *routeProgress) allCandidates(position geo.Point, east, north float64) []routeCandidate {
	candidates := make([]routeCandidate, 0, len(r.path.Points)-1)
	for segment := 0; segment < len(r.path.Points)-1; segment++ {
		candidates = append(candidates, r.candidate(position, segment, 0, east, north))
	}
	return candidates
}

func (r *routeProgress) hasOtherLeg(candidates []routeCandidate, match routeMatch) bool {
	for _, candidate := range candidates {
		if r.ringGap(candidate.progress, match.progress) > legSpanM {
			return true
		}
	}
	return false
}

func (r *routeProgress) ringGap(a, b float64) float64 {
	length := r.path.Length()
	gap := math.Mod(math.Abs(a-b), length)
	return min(gap, length-gap)
}

func (r *routeProgress) nearAnchor(match routeMatch) routeMatch {
	length := r.path.Length()
	match.progress += math.Round((r.anchor-match.progress)/length) * length
	return match
}

func (r *routeProgress) windowMatch(position geo.Point, east, north float64) (routeMatch, bool) {
	from, to := r.window()
	length := r.path.Length()
	last := len(r.path.Points) - 1
	lap := math.Floor(from / length)
	segment := r.path.Segment(from - lap*length)
	candidates := make([]routeCandidate, 0, last)
	for visited := 0; visited <= last && r.path.Cum[segment]+lap*length <= to; visited++ {
		candidate := r.candidate(position, segment, lap*length, east, north)
		if candidate.progress >= from && candidate.progress <= to {
			candidate.ahead = candidate.progress - r.anchor
			candidates = append(candidates, candidate)
		}
		segment++
		if segment == last {
			segment = 0
			lap++
		}
	}
	if len(candidates) == 0 {
		return routeMatch{}, false
	}
	return pickCandidate(candidates, true), true
}

func (r *routeProgress) window() (from, to float64) {
	reach := windowAheadM + r.reach()
	from = r.anchor - windowBehindM
	to = r.anchor + min(reach, r.path.Length()-windowBehindM)
	return from, to
}

func (r *routeProgress) reach() float64 {
	if r.straying {
		return r.travelledM * travelMargin
	}
	return maxBusSpeedMS * windowSpeedMargin * r.lastAt.Sub(r.anchorAt).Seconds()
}

func (r *routeProgress) candidate(position geo.Point, segment int, offset, east, north float64) routeCandidate {
	a, b := r.path.Points[segment], r.path.Points[segment+1]
	lonScale := metersPerDegree * math.Cos(position.Lat*math.Pi/180)
	ax := (a.Lon - position.Lon) * lonScale
	ay := (a.Lat - position.Lat) * metersPerDegree
	dx := (b.Lon - a.Lon) * lonScale
	dy := (b.Lat - a.Lat) * metersPerDegree
	fraction, squared := 0.0, dx*dx+dy*dy
	if squared > 0 {
		fraction = math.Max(0, math.Min(1, -(ax*dx+ay*dy)/squared))
	}
	course := math.Inf(-1)
	if squared > 0 && (east != 0 || north != 0) {
		course = (dx*east + dy*north) / math.Sqrt(squared)
	}
	cum := r.path.Cum
	return routeCandidate{
		routeMatch: routeMatch{
			distance: math.Hypot(ax+fraction*dx, ay+fraction*dy),
			segment:  segment,
			fraction: fraction,
			progress: offset + cum[segment] + fraction*(cum[segment+1]-cum[segment]),
		},
		course: course,
	}
}

func pickCandidate(candidates []routeCandidate, byAhead bool) routeMatch {
	eligible := eligibleCandidates(candidates)
	if !byAhead {
		return closestCandidate(eligible, math.Inf(1))
	}
	nearest := math.Inf(1)
	for _, candidate := range eligible {
		nearest = min(nearest, candidate.ahead)
	}
	return closestCandidate(eligible, nearest+legSpanM)
}

func eligibleCandidates(candidates []routeCandidate) []routeCandidate {
	best := math.Inf(1)
	for _, candidate := range candidates {
		best = min(best, candidate.distance)
	}
	near := make([]routeCandidate, 0, len(candidates))
	aligned := false
	for _, candidate := range candidates {
		if candidate.distance <= best+courseToleranceM {
			near = append(near, candidate)
			aligned = aligned || candidate.course > 0
		}
	}
	if !aligned {
		return near
	}
	eligible := make([]routeCandidate, 0, len(near))
	for _, candidate := range near {
		if candidate.course > 0 {
			eligible = append(eligible, candidate)
		}
	}
	return eligible
}

func closestCandidate(candidates []routeCandidate, maxAhead float64) routeMatch {
	chosen := -1
	for i, candidate := range candidates {
		if candidate.ahead > maxAhead {
			continue
		}
		if chosen < 0 || candidate.distance < candidates[chosen].distance {
			chosen = i
		}
	}
	return candidates[chosen].routeMatch
}
