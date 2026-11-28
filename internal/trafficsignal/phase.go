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
	return WaitUntilGreen(at, offset) == 0
}

// WaitUntilGreen returns the simulated time until the current approach can pass.
func WaitUntilGreen(at time.Time, offset int) time.Duration {
	second := cycleSecond(at, offset)
	switch {
	case second < phases[0].Seconds:
		return time.Duration(phases[0].Seconds-second)*time.Second - time.Duration(at.Nanosecond())
	case second >= phases[0].Seconds+phases[1].Seconds:
		return time.Duration(cycleSeconds+phases[0].Seconds-second)*time.Second - time.Duration(at.Nanosecond())
	default:
		return 0
	}
}

func cycleSecond(at time.Time, offset int) int {
	second := (at.Unix()%cycleSeconds + int64(offset%cycleSeconds)) % cycleSeconds
	return int((second + cycleSeconds) % cycleSeconds)
}
