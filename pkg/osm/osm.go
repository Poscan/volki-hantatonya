// Package osm загружает дорожную сеть OpenStreetMap через Overpass API
// один раз и сохраняет её в бинарный файл (gob + gzip): следующие запуски
// читают дороги из файла и в сеть не ходят.
package osm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/rs/zerolog"

	"surgut-transit/pkg/geo"
)

// DefaultHighways — классы дорог OSM, загружаемые для построения графов.
var DefaultHighways = []string{
	"motorway", "motorway_link", "trunk", "trunk_link",
	"primary", "primary_link", "secondary", "secondary_link",
	"tertiary", "tertiary_link", "unclassified", "residential",
	"living_street", "busway", "service", "pedestrian", "track",
}

// Config — откуда и что выгружать.
type Config struct {
	// OverpassURLs — адреса Overpass API; при ошибке пробуется следующий
	OverpassURLs []string `yaml:"overpass_urls"`
	// BBox — область выгрузки
	BBox geo.BBox `yaml:"bbox"`
	// CachePath — бинарный файл кэша; пусто — без кэша
	CachePath string `yaml:"cache_path"`
	// Timeout — таймаут запроса к Overpass
	Timeout time.Duration `yaml:"timeout"`
	// Attempts — сколько раз обойти список зеркал; 0 — 3
	Attempts int `yaml:"attempts"`
	// Highways — классы дорог; пусто — DefaultHighways
	Highways []string `yaml:"highways"`
}

func (c Config) Validate() error {
	if !c.BBox.Valid() {
		return fmt.Errorf("osm.bbox is invalid: %+v", c.BBox)
	}
	if len(c.OverpassURLs) == 0 && c.CachePath == "" {
		return errors.New("osm: overpass_urls or cache_path is required")
	}

	return nil
}

// Node — узел OSM.
type Node struct {
	ID              int64   `json:"id"`
	Lat             float64 `json:"lat"`
	Lon             float64 `json:"lon"`
	SignalDirection string  `json:"-"`
}

// Way — линия OSM: последовательность узлов и теги.
type Way struct {
	ID    int64             `json:"id"`
	Nodes []int64           `json:"nodes"`
	Tags  map[string]string `json:"tags"`
}

// StopKind — как остановка размечена в OSM.
type StopKind uint8

const (
	// StopPlatform — место ожидания у дороги: highway=bus_stop или public_transport=platform
	StopPlatform StopKind = iota + 1
	// StopPosition — точка остановки автобуса на самой дороге: public_transport=stop_position
	StopPosition
)

// Stop — реальная автобусная остановка OSM.
type Stop struct {
	ID   int64
	Lat  float64
	Lon  float64
	Name string
	Kind StopKind
}

// Route — автобусный маршрут OSM (relation route=bus): одно направление
// или кольцо.
type Route struct {
	ID     int64
	Ref    string
	Name   string
	From   string
	To     string
	Colour string
	// Ways — геометрия линий маршрута в порядке следования участников relation
	// (каждая линия может быть записана в любую сторону; обрезано по bbox)
	Ways [][]geo.Point
}

// Data — выгрузка дорожной сети.
type Data struct {
	Nodes map[int64]Node
	Ways  []Way
	// Stops — автобусные остановки в bbox
	Stops []Stop
	// Routes — автобусные маршруты OSM, проходящие через bbox
	Routes                 []Route
	TrafficSignals         []Node
	TrafficSignalsLoaded   bool
	TurnRestrictions       []TurnRestriction
	TurnRestrictionsLoaded bool
	// Timestamp — актуальность данных OSM по версии Overpass
	Timestamp string
	// Source — откуда загружено: кэш или адрес Overpass
	Source string
}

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

// Load читает дорожную сеть из бинарного кэша, а если его нет — один раз
// выгружает из Overpass и сохраняет в кэш.
func Load(ctx context.Context, cfg Config, logger *zerolog.Logger) (*Data, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}

	if cfg.CachePath != "" {
		data, err := ReadCache(cfg.CachePath)
		switch {
		case err == nil:
			data = upgradeRestrictionCache(ctx, cfg, data, logger)
			loadCachedTrafficSignals(ctx, cfg, data, logger)
			data.Source = "cache:" + cfg.CachePath
			logger.Info().
				Str("code", "osm_cache_loaded").
				Str("path", cfg.CachePath).
				Int("nodes", len(data.Nodes)).
				Int("ways", len(data.Ways)).
				Int("turn_restrictions", len(data.TurnRestrictions)).
				Str("osm_timestamp", data.Timestamp).
				Msg("OSM: дорожная сеть загружена из файла")

			return data, nil
		case errors.Is(err, os.ErrNotExist):
		default:
			// битый или устаревший файл не должен ронять сервис: выгрузим заново
			logger.Warn().Err(err).Str("code", "osm_cache_invalid").Str("path", cfg.CachePath).
				Msg("OSM: файл кэша не читается, выгружаю дороги заново")
		}
	}

	if len(cfg.OverpassURLs) == 0 {
		return nil, fmt.Errorf("osm: cache %s not found and overpass_urls is empty", cfg.CachePath)
	}

	data, err := fetchAny(ctx, cfg, logger)
	if err != nil {
		return nil, err
	}

	if cfg.CachePath != "" {
		if err := WriteCache(cfg.CachePath, data); err != nil {
			logger.Warn().Err(err).Str("code", "osm_cache_write_error").Msg("OSM: не удалось сохранить кэш")
		} else {
			logger.Info().Str("code", "osm_cache_saved").Str("path", cfg.CachePath).
				Msg("OSM: дорожная сеть сохранена в файл, следующие запуски пойдут без сети")
		}
	}

	return data, nil
}

// fetchAny обходит зеркала Overpass по кругу cfg.Attempts раз с паузой между кругами.
func fetchAny(ctx context.Context, cfg Config, logger *zerolog.Logger) (*Data, error) {
	attempts := cfg.Attempts
	if attempts <= 0 {
		attempts = 3
	}
	client := newHTTPClient(cfg.Timeout)
	query := Query(cfg)

	var errs []error
	for attempt := 1; attempt <= attempts; attempt++ {
		if attempt > 1 {
			pause := time.Duration(attempt-1) * 5 * time.Second
			logger.Info().Str("code", "osm_fetch_retry").Int("attempt", attempt).Dur("pause", pause).
				Msg("OSM: все зеркала недоступны, повторяю")
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(pause):
			}
		}

		for _, endpoint := range cfg.OverpassURLs {
			logger.Info().
				Str("code", "osm_fetch_start").
				Str("endpoint", endpoint).
				Int("attempt", attempt).
				Any("bbox", cfg.BBox).
				Msg("OSM: выгрузка дорожной сети из Overpass, это может занять пару минут")

			started := time.Now()
			data, err := fetch(ctx, client, endpoint, query, cfg.Timeout)
			if err != nil {
				logger.Warn().Err(err).Str("code", "osm_fetch_error").Str("endpoint", endpoint).
					Int("attempt", attempt).Dur("took", time.Since(started)).Msg("OSM: ошибка выгрузки")
				errs = append(errs, fmt.Errorf("%s (attempt %d): %w", endpoint, attempt, err))
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}

				continue
			}
			data.Source = endpoint

			logger.Info().
				Str("code", "osm_fetch_finish").
				Str("endpoint", endpoint).
				Int("nodes", len(data.Nodes)).
				Int("ways", len(data.Ways)).
				Int("turn_restrictions", len(data.TurnRestrictions)).
				Dur("took", time.Since(started)).
				Msg("OSM: дорожная сеть выгружена")

			return data, nil
		}
	}

	return nil, fmt.Errorf("osm: overpass fetch failed: %w", errors.Join(errs...))
}

// newHTTPClient — клиент с быстрым отказом на подключении: недоступное зеркало
// не должно съедать весь таймаут запроса.
func newHTTPClient(timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = 180 * time.Second
	}
	dialer := &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 15 * time.Second}

	return &http.Client{
		Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           dialer.DialContext,
			TLSHandshakeTimeout:   15 * time.Second,
			ResponseHeaderTimeout: timeout + 30*time.Second,
			ForceAttemptHTTP2:     true,
		},
	}
}

func fetch(ctx context.Context, client *http.Client, endpoint, query string, timeout time.Duration) (*Data, error) {
	if timeout <= 0 {
		timeout = 180 * time.Second
	}
	// Overpass может ответить позже своего таймаута: даём запас
	ctx, cancel := context.WithTimeout(ctx, timeout+60*time.Second)
	defer cancel()
	body, err := queryOverpass(ctx, client, endpoint, query)
	if err != nil {
		return nil, err
	}
	return parse(body)
}

type overpassStatusError struct {
	code int
	body string
}

func (err *overpassStatusError) Error() string {
	return fmt.Sprintf("status %d: %s", err.code, err.body)
}

func queryOverpassGET(ctx context.Context, client *http.Client, endpoint, query string) ([]byte, error) {
	target, err := url.Parse(endpoint)
	if err != nil {
		return nil, err
	}
	values := target.Query()
	values.Set("data", query)
	target.RawQuery = values.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, err
	}
	return executeOverpassRequest(client, req)
}

func queryOverpass(ctx context.Context, client *http.Client, endpoint, query string) ([]byte, error) {
	// Use GET for the normal, compact city query. Longer custom highway
	// filters stay in a POST body to avoid proxy URL length limits.
	const maxCompactURL = 1800
	if len(endpoint)+len(url.QueryEscape(query))+6 <= maxCompactURL {
		body, err := queryOverpassGET(ctx, client, endpoint, query)
		if err == nil {
			return body, nil
		}
		var status *overpassStatusError
		if !errors.As(err, &status) || (status.code != http.StatusMethodNotAllowed && status.code != http.StatusRequestURITooLong) {
			return nil, err
		}
	}
	return queryOverpassPOST(ctx, client, endpoint, query)
}

func queryOverpassPOST(ctx context.Context, client *http.Client, endpoint, query string) ([]byte, error) {
	form := url.Values{"data": {query}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return executeOverpassRequest(client, req)
}

func executeOverpassRequest(client *http.Client, req *http.Request) ([]byte, error) {
	req.Header.Set("User-Agent", "surgut-transit-simulator/0.1")

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read body: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, &overpassStatusError{code: resp.StatusCode, body: truncate(string(body), 300)}
	}

	return body, nil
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

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}

	return s[:n] + "…"
}
