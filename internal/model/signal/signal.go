// Package signal — светофоры OSM на карте и цикл их фаз.
package signal

// Signal — светофор: узел OSM и сдвиг его цикла.
type Signal struct {
	ID  int64   `json:"id"`
	Lat float64 `json:"lat"`
	Lon float64 `json:"lon"`
	// Offset — сдвиг фазы, с
	Offset int `json:"offset"`
}

// Phase — сигнал и его длительность в цикле.
type Phase struct {
	Color   string `json:"color"`
	Seconds int    `json:"seconds"`
}

// Signals — светофоры в области карты и общий цикл фаз.
type Signals struct {
	// Available — светофоры выгружены из OSM
	Available bool     `json:"available"`
	Signals   []Signal `json:"signals"`
	Phases    []Phase  `json:"phases"`
}
