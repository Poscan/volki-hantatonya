package http

import (
	"fmt"
	"net/url"
	"strconv"
	"time"

	"surgut-transit/internal/model"
	"surgut-transit/internal/service/assessment"
)

const maxDepartureSpan = 24 * time.Hour

type fleetConfig struct {
	speed      int
	routes     []*model.Route
	startAt    time.Time
	departures []time.Time
	gpsGapSeed *uint64
}

func (d *Demo) fleetConfig(rawQuery string) (fleetConfig, error) {
	query, err := url.ParseQuery(rawQuery)
	if err != nil {
		return fleetConfig{}, fmt.Errorf("Некорректные параметры запроса")
	}
	config, err := d.fleetOptions(query)
	if err != nil {
		return fleetConfig{}, err
	}
	if values, enabled := query["gps_gap_seed"]; enabled {
		seed, err := strconv.ParseUint(query.Get("gps_gap_seed"), 10, 64)
		if err != nil || len(values) != 1 {
			return fleetConfig{}, fmt.Errorf("gps_gap_seed должен быть неотрицательным целым числом")
		}
		config.gpsGapSeed = &seed
	}
	return config, nil
}

func (d *Demo) fleetOptions(query url.Values) (fleetConfig, error) {
	speed, err := fleetInt(query, "speed", 120, 1, 1000)
	if err != nil {
		return fleetConfig{}, err
	}
	count, err := fleetInt(query, "count", 3, 1, assessment.MaxFleetBuses)
	if err != nil {
		return fleetConfig{}, err
	}
	departures, startAt, err := fleetDepartures(query, count)
	if err != nil {
		return fleetConfig{}, err
	}
	var routes []*model.Route
	if ids := query["route_id"]; len(ids) > 0 {
		seen := make(map[string]bool, len(ids))
		for _, id := range ids {
			route := d.routes.FindByID(id)
			if route == nil {
				return fleetConfig{}, fmt.Errorf("Маршрут %q не найден", id)
			}
			if seen[id] {
				return fleetConfig{}, fmt.Errorf("Маршрут %q выбран повторно", id)
			}
			seen[id] = true
			routes = append(routes, route)
		}
	} else {
		routes = d.routes.FindAll()
	}
	return fleetConfig{speed: speed, routes: routes, startAt: startAt, departures: departures}, nil
}

func fleetDepartures(query url.Values, count int) ([]time.Time, time.Time, error) {
	departures := make([]time.Time, count)
	if values := query["departure"]; len(values) > 0 {
		if query.Has("start_at") || query.Has("start_interval_s") {
			return nil, time.Time{}, fmt.Errorf("Задайте расписание или время и интервал старта")
		}
		if len(values) != count {
			return nil, time.Time{}, fmt.Errorf("Укажите время старта для каждого автобуса (%d)", count)
		}
		var first, last time.Time
		for i, value := range values {
			at, err := parseDeparture(value)
			if err != nil {
				return nil, time.Time{}, err
			}
			departures[i] = at
			if i == 0 || at.Before(first) {
				first = at
			}
			if i == 0 || at.After(last) {
				last = at
			}
		}
		if last.Sub(first) > maxDepartureSpan {
			return nil, time.Time{}, fmt.Errorf("Между первым и последним выездом должно быть не более 24 часов")
		}
		return departures, first, nil
	}

	startAt := liveStart
	if values := query["start_at"]; len(values) > 0 {
		if len(values) != 1 {
			return nil, time.Time{}, fmt.Errorf("Укажите одно время первого выезда")
		}
		at, err := parseDeparture(values[0])
		if err != nil {
			return nil, time.Time{}, err
		}
		startAt = at
	}
	interval, err := fleetInt(query, "start_interval_s", 0, 0, int(maxDepartureSpan.Seconds())/max(1, count-1))
	if err != nil {
		return nil, time.Time{}, err
	}
	for i := range departures {
		departures[i] = startAt.Add(time.Duration(i*interval) * time.Second)
	}
	return departures, startAt, nil
}

func parseDeparture(value string) (time.Time, error) {
	at, err := time.Parse(time.RFC3339, value)
	_, offset := at.Zone()
	if err != nil || at.Year() < 1 || at.Year() > 9998 || offset <= -86400 || offset >= 86400 {
		return time.Time{}, fmt.Errorf("Время выезда %q должно быть в формате RFC3339", value)
	}
	return at, nil
}

func fleetInt(query url.Values, key string, fallback, minValue, maxValue int) (int, error) {
	values := query[key]
	if len(values) == 0 {
		return fallback, nil
	}
	value, err := strconv.Atoi(values[0])
	if len(values) != 1 || err != nil || value < minValue || value > maxValue {
		return 0, fmt.Errorf("%s должен быть целым числом от %d до %d", key, minValue, maxValue)
	}
	return value, nil
}
