package osm

import (
	"context"
	"fmt"
	"time"

	"github.com/rs/zerolog"

	"surgut-transit/pkg/geo"
)

func bboxQuery(b geo.BBox) string {
	return fmt.Sprintf("(%f,%f,%f,%f)", b.South, b.West, b.North, b.East)
}

// Fill only the signal layer in road caches created before signals were stored.
func loadCachedTrafficSignals(ctx context.Context, cfg Config, data *Data, logger *zerolog.Logger) {
	if data.TrafficSignalsLoaded || len(cfg.OverpassURLs) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 16*time.Second)
	defer cancel()
	client := newHTTPClient(5 * time.Second)
	defer client.CloseIdleConnections()
	query := `[out:json][timeout:5];node["highway"="traffic_signals"]` + bboxQuery(cfg.BBox) + ";out body;"
	for _, endpoint := range cfg.OverpassURLs {
		if ctx.Err() != nil {
			return
		}
		request, stop := context.WithTimeout(ctx, 8*time.Second)
		body, err := queryOverpass(request, client, endpoint, query)
		stop()
		var result response
		if err == nil {
			result, err = decodeResponse(body)
		}
		if err != nil || result.Elements == nil {
			logger.Warn().Err(err).Str("endpoint", endpoint).Msg("OSM: не удалось загрузить светофоры")
			continue
		}
		for _, el := range result.Elements {
			if el.Type == "node" && cfg.BBox.Contains(geo.Point{Lat: el.Lat, Lon: el.Lon}) {
				data.TrafficSignals = append(data.TrafficSignals, trafficSignalNode(el))
			}
		}
		data.TrafficSignalsLoaded = true
		if err := WriteCache(cfg.CachePath, data); err != nil {
			logger.Warn().Err(err).Msg("OSM: не удалось сохранить светофоры в кэше")
		}
		return
	}
}

func trafficSignalNode(el element) Node {
	return Node{ID: el.ID, Lat: el.Lat, Lon: el.Lon, SignalDirection: el.Tags["traffic_signals:direction"]}
}
