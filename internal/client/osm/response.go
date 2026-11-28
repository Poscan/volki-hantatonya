package osm

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"surgut-transit/pkg/geo"
)

type element struct {
	Type    string            `json:"type"`
	ID      int64             `json:"id"`
	Lat     float64           `json:"lat"`
	Lon     float64           `json:"lon"`
	Nodes   []int64           `json:"nodes"`
	Tags    map[string]string `json:"tags"`
	Members []member          `json:"members"`
}

type member struct {
	Type string `json:"type"`
	Role string `json:"role"`
	Ref  int64  `json:"ref"`
	// Geometry — точки линии (out geom); вне bbox Overpass отдаёт null
	Geometry []*struct {
		Lat float64 `json:"lat"`
		Lon float64 `json:"lon"`
	} `json:"geometry"`
}

type response struct {
	OSM3S struct {
		TimestampOSMBase string `json:"timestamp_osm_base"`
	} `json:"osm3s"`
	Elements []element `json:"elements"`
	Remark   string    `json:"remark"`
}

func decodeResponse(raw []byte) (response, error) {
	var resp response
	if err := json.Unmarshal(raw, &resp); err != nil {
		return response{}, fmt.Errorf("decode overpass json: %w", err)
	}
	if resp.Remark != "" && strings.Contains(strings.ToLower(resp.Remark), "error") {
		return response{}, fmt.Errorf("overpass: %s", resp.Remark)
	}

	return resp, nil
}

func parse(raw []byte) (*Data, error) {
	resp, err := decodeResponse(raw)
	if err != nil {
		return nil, err
	}
	data := &Data{Nodes: map[int64]Node{}, Timestamp: resp.OSM3S.TimestampOSMBase, TrafficSignalsLoaded: true, TurnRestrictionsLoaded: true}
	for _, el := range resp.Elements {
		switch el.Type {
		case "node":

			node := Node{ID: el.ID, Lat: el.Lat, Lon: el.Lon}
			data.Nodes[el.ID] = node
			if el.Tags["highway"] == "traffic_signals" {
				data.TrafficSignals = append(data.TrafficSignals, trafficSignalNode(el))
			}
			if kind := stopKind(el.Tags); kind != 0 {
				data.Stops = append(data.Stops, Stop{ID: el.ID, Lat: el.Lat, Lon: el.Lon, Name: stopName(el.Tags), Kind: kind})
			}
		case "way":
			data.Ways = append(data.Ways, Way{ID: el.ID, Nodes: el.Nodes, Tags: el.Tags})
		case "relation":
			if route, ok := parseRoute(el); ok {
				data.Routes = append(data.Routes, route)
			} else if restriction, ok := parseRestriction(el); ok {
				data.TurnRestrictions = append(data.TurnRestrictions, restriction)
			}
		}
	}
	if len(data.Ways) == 0 {
		return nil, errors.New("no roads in response")
	}

	return data, nil
}

// parseRoute — маршрут из relation: берутся линии пути (роль пустая,
// forward или backward), платформы и stop_position пропускаются — остановки
// привязываются к пути отдельно.
func parseRoute(el element) (Route, bool) {
	if el.Tags["type"] != "route" || el.Tags["route"] != "bus" {
		return Route{}, false
	}
	route := Route{
		ID:     el.ID,
		Ref:    strings.TrimSpace(el.Tags["ref"]),
		Name:   strings.TrimSpace(el.Tags["name"]),
		From:   strings.TrimSpace(el.Tags["from"]),
		To:     strings.TrimSpace(el.Tags["to"]),
		Colour: strings.TrimSpace(el.Tags["colour"]),
	}
	for _, m := range el.Members {
		if m.Type != "way" || (m.Role != "" && m.Role != "forward" && m.Role != "backward") {
			continue
		}
		var line []geo.Point
		for _, p := range m.Geometry {
			if p != nil {
				line = append(line, geo.Point{Lat: p.Lat, Lon: p.Lon})
			}
		}
		if len(line) >= 2 {
			route.Ways = append(route.Ways, line)
		}
	}

	return route, len(route.Ways) > 0
}

// stopKind — вид автобусной остановки по тегам узла; 0 — не остановка.
func stopKind(tags map[string]string) StopKind {
	switch {
	case tags["highway"] == "bus_stop":
		return StopPlatform
	case tags["public_transport"] == "platform" && tags["bus"] == "yes":
		return StopPlatform
	case tags["public_transport"] == "stop_position" && tags["bus"] == "yes":
		return StopPosition
	}

	return 0
}

func stopName(tags map[string]string) string {
	for _, key := range []string{"name", "name:ru", "official_name", "alt_name"} {
		if v := strings.TrimSpace(tags[key]); v != "" {
			return v
		}
	}

	return ""
}
