// Package trafficsignal defines the simulated cycle shared by movement and the map.
package trafficsignal

import "time"

const cycleSeconds = 60

type Phase struct {
	Color   string `json:"color"`
	Seconds int    `json:"seconds"`
}

var phases = [...]Phase{
	{Color: "red", Seconds: 30},
	{Color: "green", Seconds: 26},
	{Color: "yellow", Seconds: 4},
}

func Phases() [len(phases)]Phase { return phases }

func Offset(id int64) int {
	return int((id%cycleSeconds*17%cycleSeconds + cycleSeconds) % cycleSeconds)
}

func Green(at time.Time, offset int) bool {
	second := int((at.Unix()%cycleSeconds + int64(offset) + cycleSeconds) % cycleSeconds)
	return second >= phases[0].Seconds && second < phases[0].Seconds+phases[1].Seconds
}
