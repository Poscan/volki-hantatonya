package osm

import (
	"fmt"
	"strings"
)

// Query — запрос Overpass QL: дороги нужных классов в bbox с их узлами,
// светофоры, автобусные остановки и маршруты (relation) с геометрией.
func Query(cfg Config) string {
	highways := cfg.Highways
	if len(highways) == 0 {
		highways = DefaultHighways
	}
	timeout := int(cfg.Timeout.Seconds())
	if timeout <= 0 {
		timeout = 180
	}
	bbox := bboxQuery(cfg.BBox)

	return fmt.Sprintf(`[out:json][timeout:%d];
(
  way["highway"~"^(%s)$"]["area"!="yes"]%s;
  node["highway"="bus_stop"]%s;
  node["highway"="traffic_signals"]%s;
  node["public_transport"="platform"]["bus"="yes"]%s;
  node["public_transport"="stop_position"]["bus"="yes"]%s;
);
(._;>;);
out body;
(
  rel[type=restriction]%s;
  rel[type="restriction:bus"]%s;
  rel[type="restriction:psv"]%s;
  rel[type="restriction:motor_vehicle"]%s;
  rel[type="restriction:vehicle"]%s;
);
out body;
rel["type"="route"]["route"="bus"]%s;
out geom%s;`, timeout, strings.Join(highways, "|"), bbox, bbox, bbox, bbox, bbox, bbox, bbox, bbox, bbox, bbox, bbox, bbox)
}
