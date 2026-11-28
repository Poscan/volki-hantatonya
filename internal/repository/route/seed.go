package route

import (
	_ "embed"
	"encoding/json"
	"fmt"

	routemodel "surgut-transit/internal/model/route"
)

//go:embed seed.json
var seedJSON []byte

// Seed — встроенные запасные маршруты и регион госномеров автобусов.
type Seed struct {
	PlateRegion string                 `json:"plate_region"`
	Routes      []routemodel.RouteSeed `json:"routes"`
}

// LoadSeed — встроенные в бинарник начальные данные.
func LoadSeed() (*Seed, error) {
	var seed Seed
	if err := json.Unmarshal(seedJSON, &seed); err != nil {
		return nil, fmt.Errorf("seed: %w", err)
	}
	for _, r := range seed.Routes {
		if r.ID == "" || len(r.Waypoints) < 2 {
			return nil, fmt.Errorf("seed: route %q needs id and at least 2 waypoints", r.ID)
		}
	}

	return &seed, nil
}
