package osm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	buildingmodel "surgut-transit/internal/model/building"
)

const (
	// levelHeightM — высота этажа, если задана только этажность
	levelHeightM = 3
	// defaultHeightM — высота здания без данных о высоте и этажности
	defaultHeightM = 9
)

// GetBuildings выгружает контуры зданий области из Overpass; высота берётся
// из height или building:levels.
func (c *Client) GetBuildings(ctx context.Context) (*buildingmodel.Collection, error) {
	timeout := c.config.Timeout
	if timeout <= 0 {
		timeout = 180 * time.Second
	}
	query := fmt.Sprintf("[out:json][timeout:%d];way[\"building\"]%s;out tags geom;",
		int(timeout.Seconds()), bboxQuery(c.config.BBox))
	client := newHTTPClient(timeout)

	var errs []error
	for _, endpoint := range c.config.OverpassURLs {
		requestCtx, cancel := context.WithTimeout(ctx, timeout+60*time.Second)
		body, err := queryOverpass(requestCtx, client, endpoint, query)
		cancel()
		if err == nil {
			var buildings *buildingmodel.Collection
			if buildings, err = parseBuildings(body); err == nil {
				return buildings, nil
			}
		}
		c.logger.Warn().Err(err).Str("code", "osm_buildings_fetch_error").Str("endpoint", endpoint).
			Msg("OSM: ошибка выгрузки зданий")
		errs = append(errs, fmt.Errorf("%s: %w", endpoint, err))
		if ctx.Err() != nil {
			break
		}
	}

	return nil, fmt.Errorf("osm: buildings fetch failed: %w", errors.Join(errs...))
}

func parseBuildings(body []byte) (*buildingmodel.Collection, error) {
	var response struct {
		Elements []struct {
			Tags     map[string]string `json:"tags"`
			Geometry []struct {
				Lat float64 `json:"lat"`
				Lon float64 `json:"lon"`
			} `json:"geometry"`
		} `json:"elements"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		return nil, fmt.Errorf("decode buildings: %w", err)
	}

	result := &buildingmodel.Collection{Type: "FeatureCollection"}
	for _, element := range response.Elements {
		n := len(element.Geometry)
		// замкнутый контур — не меньше трёх углов и повтор первой точки
		if n < 4 || element.Geometry[0] != element.Geometry[n-1] {
			continue
		}
		ring := make([][2]float64, n)
		for i, p := range element.Geometry {
			ring[i] = [2]float64{p.Lon, p.Lat}
		}
		result.Features = append(result.Features, buildingmodel.Feature{
			Type:       "Feature",
			Properties: buildingmodel.Properties{Height: buildingHeight(element.Tags)},
			Geometry:   buildingmodel.Geometry{Type: "Polygon", Coordinates: [][][2]float64{ring}},
		})
	}
	if len(result.Features) == 0 {
		return nil, errors.New("no buildings in response")
	}

	return result, nil
}

func buildingHeight(tags map[string]string) float64 {
	if h, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(tags["height"], "m")), 64); err == nil && h > 0 && h < 500 {
		return h
	}
	if levels, err := strconv.ParseFloat(tags["building:levels"], 64); err == nil && levels > 0 && levels < 100 {
		return levels * levelHeightM
	}

	return defaultHeightM
}
