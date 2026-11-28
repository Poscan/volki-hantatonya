package simulator

import (
	"math"
	"sort"
	"time"

	"surgut-transit/internal/algo/trafficsignal"
)

func redSignalAhead(b *bus, horizon float64, at time.Time) (gap, distance float64) {
	passes := b.route.Signals
	start := sort.Search(len(passes), func(i int) bool { return passes[i].Distance >= b.state.Distance })
	length := b.route.Length()
	for step := range len(passes) {
		index := start + step
		pass := passes[index%len(passes)]
		gap := pass.Distance - b.state.Distance
		if index >= len(passes) {
			gap += length
		}
		if gap > horizon {
			break
		}
		if !trafficsignal.Green(at, pass.Offset) {
			return gap, pass.Distance
		}
	}
	return math.Inf(1), 0
}
