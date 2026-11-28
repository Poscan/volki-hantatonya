package simulator

import (
	"math/rand/v2"
	"time"

	vehiclemodel "surgut-transit/internal/model/vehicle"
)

const gpsRound = 2 * time.Minute

type gpsLoss struct {
	start time.Time
	end   time.Time
}

type gpsOutages struct {
	random    *rand.Rand
	nextRound time.Time
}

func newGPSOutages(seed uint64) *gpsOutages {
	return &gpsOutages{random: rand.New(rand.NewPCG(seed, seed^0x169c795fc90f3dbd))}
}

func (g *gpsOutages) schedule(now time.Time, buses []*bus) {
	if now.Before(g.nextRound) {
		return
	}
	g.nextRound = now.Add(gpsRound)
	var routeOrder []string
	groups := make(map[string][]*bus)
	for _, bus := range buses {
		id := bus.state.RouteID
		if len(groups[id]) == 0 {
			routeOrder = append(routeOrder, id)
		}
		groups[id] = append(groups[id], bus)
	}
	for _, i := range g.random.Perm(len(routeOrder))[:(len(routeOrder)+2)/3] {
		group := groups[routeOrder[i]]
		bus := group[g.random.IntN(len(group))]
		start := now.Add(time.Duration(5+g.random.IntN(26)) * time.Second)
		bus.gpsLoss = gpsLoss{start: start, end: start.Add(time.Duration(20+g.random.IntN(41)) * time.Second)}
	}
}

func (b *bus) gpsObservation(now time.Time) vehiclemodel.Vehicle {
	if !now.Before(b.gpsLoss.start) && now.Before(b.gpsLoss.end) {
		last := b.lastGPS
		last.GPSUnavailable = true
		return last
	}
	b.lastGPS = b.state
	return b.state
}
