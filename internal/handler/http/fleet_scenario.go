package http

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"surgut-transit/internal/service/assessment"
)

type fleetScenarioRequest struct {
	Count                *int                `json:"count"`
	Speed                *int                `json:"speed"`
	RouteIDs             []string            `json:"routeIds"`
	StartAt              *string             `json:"startAt"`
	StartIntervalSeconds *int                `json:"startIntervalSeconds"`
	Departures           *[]string           `json:"departures"`
	Seed                 uint64              `json:"seed"`
	TrafficSignals       bool                `json:"trafficSignals"`
	RandomGPSGaps        bool                `json:"randomGPSGaps"`
	Events               []fleetEventRequest `json:"events"`
	Rules                fleetRulesRequest   `json:"rules"`
}

type fleetEventRequest struct {
	Trips []int `json:"trips"`
	scenarioActionRequest
}

type fleetRulesRequest struct {
	ThresholdM          *float64 `json:"thresholdM"`
	MinDeviationSeconds *int     `json:"minDeviationSeconds"`
	EarlySeconds        *int     `json:"earlySeconds"`
	LateSeconds         *int     `json:"lateSeconds"`
	MinStopFraction     *float64 `json:"minStopFraction"`
}

func (d *Demo) streamScenario(w http.ResponseWriter, r *http.Request, _ map[string]string) {
	var req *fleetScenarioRequest
	if !decodeScenarioRequest(w, r, &req) || req == nil {
		http.Error(w, "Ожидается один JSON-объект прогона размером до 64 КиБ", http.StatusBadRequest)
		return
	}
	if req.Departures != nil && len(*req.Departures) == 0 {
		http.Error(w, "Список времени выезда departures пуст", http.StatusBadRequest)
		return
	}
	config, err := d.fleetOptions(req.options())
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if len(config.routes) == 0 {
		http.Error(w, "Нет маршрутов для симуляции", http.StatusNotFound)
		return
	}
	events, err := req.eventsByTrip(len(config.departures))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	options := assessment.FleetScenarioOptions{
		TrafficSignals: req.TrafficSignals, SignalMatcher: d.signalMatcher,
	}
	demo, err := assessment.NewScenarioFleetRun(config.routes, config.departures, d.graph, events, req.Seed, req.Rules.resolve(), options)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, assessment.ErrNoDetour) {
			status = http.StatusUnprocessableEntity
		}
		http.Error(w, err.Error(), status)
		return
	}
	if req.RandomGPSGaps {
		config.gpsGapSeed = &req.Seed
	}
	d.serveFleet(w, r, config, demo)
}

// Translate the common launch options to the same inputs used by GET.
func (req fleetScenarioRequest) options() url.Values {
	options := url.Values{"route_id": req.RouteIDs}
	for _, opt := range []struct {
		name  string
		value *int
	}{
		{"count", req.Count}, {"speed", req.Speed}, {"start_interval_s", req.StartIntervalSeconds},
	} {
		if opt.value != nil {
			options.Set(opt.name, strconv.Itoa(*opt.value))
		}
	}
	if req.StartAt != nil {
		options.Set("start_at", *req.StartAt)
	}
	if req.Departures != nil {
		options["departure"] = *req.Departures
	}
	return options
}

func (req fleetScenarioRequest) eventsByTrip(count int) ([][]assessment.ScenarioEvent, error) {
	events := make([][]assessment.ScenarioEvent, count)
	for i, choice := range req.Events {
		if len(choice.Trips) == 0 {
			return nil, fmt.Errorf("событие %d: укажите номера рейсов в trips", i+1)
		}
		event, err := choice.event()
		if err != nil {
			return nil, fmt.Errorf("событие %d: %w", i+1, err)
		}
		seen := make(map[int]bool, len(choice.Trips))
		for _, trip := range choice.Trips {
			if trip < 1 || trip > count {
				return nil, fmt.Errorf("событие %d: номер рейса %d вне диапазона от 1 до %d", i+1, trip, count)
			}
			if seen[trip] {
				return nil, fmt.Errorf("событие %d: рейс %d выбран повторно", i+1, trip)
			}
			seen[trip] = true
			events[trip-1] = append(events[trip-1], event)
		}
	}
	return events, nil
}

func (req fleetRulesRequest) resolve() assessment.Rules {
	rules := assessment.DefaultRules()
	if req.ThresholdM != nil {
		rules.ThresholdM = *req.ThresholdM
	}
	if req.MinDeviationSeconds != nil {
		rules.MinDeviationSeconds = *req.MinDeviationSeconds
	}
	if req.EarlySeconds != nil {
		rules.EarlySeconds = *req.EarlySeconds
	}
	if req.LateSeconds != nil {
		rules.LateSeconds = *req.LateSeconds
	}
	if req.MinStopFraction != nil {
		rules.MinStopFraction = *req.MinStopFraction
	}
	return rules
}
