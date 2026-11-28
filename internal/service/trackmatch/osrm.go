package trackmatch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"surgut-transit/internal/service/assessment"
	"surgut-transit/pkg/geo"
)

const MaxSamples = 10000
const maxGeometryPoints = 100000

type Config struct {
	URL         string  `yaml:"url"`
	MaxPoints   int     `yaml:"max_points"`
	GPSAccuracy float64 `yaml:"gps_accuracy_m"`
}

type Client struct {
	endpoint   url.URL
	maxPoints  int
	accuracy   string
	httpClient http.Client
	inFlight   chan struct{}
}

func New(cfg Config) (*Client, error) {
	if cfg.URL == "" {
		return nil, nil
	}
	endpoint, err := url.Parse(cfg.URL)
	if err != nil || endpoint.Hostname() == "" || (endpoint.Scheme != "http" && endpoint.Scheme != "https") ||
		endpoint.User != nil || endpoint.ForceQuery || endpoint.RawQuery != "" || endpoint.Fragment != "" {
		return nil, fmt.Errorf("osrm.url must be an HTTP(S) base URL without credentials, query or fragment")
	}
	if cfg.MaxPoints == 0 {
		cfg.MaxPoints = 100
	}
	if cfg.MaxPoints < 2 || cfg.MaxPoints > 100 {
		return nil, fmt.Errorf("osrm.max_points must be between 2 and 100")
	}
	if cfg.GPSAccuracy == 0 {
		cfg.GPSAccuracy = 15
	}
	if math.IsNaN(cfg.GPSAccuracy) || cfg.GPSAccuracy < 1 || cfg.GPSAccuracy > 100 {
		return nil, fmt.Errorf("osrm.gps_accuracy_m must be between 1 and 100")
	}
	return &Client{
		endpoint: *endpoint, maxPoints: cfg.MaxPoints,
		accuracy: strconv.FormatFloat(cfg.GPSAccuracy, 'f', -1, 64),
		httpClient: http.Client{
			Timeout:       3 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		inFlight: make(chan struct{}, 4),
	}, nil
}

type Result struct {
	Status      string       `json:"status"`
	Matched     int          `json:"matched"`
	Total       int          `json:"total"`
	Segments    []Segment    `json:"segments"`
	Tracepoints []*geo.Point `json:"tracepoints,omitempty"` // Indexed by raw observation, nil when no match is available.

	geometryPoints int
}

type Segment struct {
	Geometry   []geo.Point `json:"geometry"`
	Confidence float64     `json:"confidence"`
	FromIndex  int         `json:"fromIndex"`
	ToIndex    int         `json:"toIndex"`
}

func (c *Client) Match(ctx context.Context, samples []assessment.Sample) (Result, error) {
	result := Result{Status: "disabled", Total: len(samples), Segments: []Segment{}}
	if c == nil {
		return result, nil
	}
	if len(samples) > MaxSamples {
		result.Status = "too_large"
		return result, nil
	}
	select {
	case c.inFlight <- struct{}{}:
		defer func() { <-c.inFlight }()
	default:
		result.Status = "busy"
		return result, nil
	}

	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	result.Tracepoints = make([]*geo.Point, len(samples))
	var matchErr error
	for start := 0; start < len(samples); {
		if !usable(samples[start]) {
			start++
			continue
		}
		end := start + 1
		for end < len(samples) && usable(samples[end]) {
			prev, next := samples[end-1].At, samples[end].At
			if next.Unix() <= prev.Unix() || next.Sub(prev) > assessment.MaxSampleGap {
				break
			}
			end++
		}
		for first := start; first+1 < end; {
			last := min(first+c.maxPoints, end)
			matchErr = c.matchChunk(ctx, samples[first:last], first, &result)
			if matchErr != nil || last == end {
				break
			}
			// Share a sample so every consecutive pair belongs to a request.
			// Each returned geometry is still rendered as its own line.
			first = last - 1
		}
		if matchErr != nil {
			break
		}
		start = end
	}

	switch {
	case result.Matched == 0 && matchErr != nil:
		result.Status = "unavailable"
	case result.Matched == 0:
		result.Status = "no_match"
	case result.Matched < result.Total || matchErr != nil:
		result.Status = "partial"
	default:
		result.Status = "matched"
	}
	return result, matchErr
}

func usable(sample assessment.Sample) bool {
	// OSRM 26.6.1 represents Unix seconds as an unsigned 32-bit integer.
	seconds := sample.At.Unix()
	return seconds >= 0 && seconds <= math.MaxUint32 && validPoint(sample.Position)
}

func validPoint(point geo.Point) bool {
	return math.Abs(point.Lat) <= 90 && math.Abs(point.Lon) <= 180
}

type coordinate []float64

func (c coordinate) point() (geo.Point, bool) {
	if len(c) != 2 {
		return geo.Point{}, false
	}
	point := geo.Point{Lon: c[0], Lat: c[1]}
	return point, validPoint(point)
}

type response struct {
	Code      string `json:"code"`
	Matchings []struct {
		Confidence float64 `json:"confidence"`
		Geometry   struct {
			Type        string       `json:"type"`
			Coordinates []coordinate `json:"coordinates"`
		} `json:"geometry"`
	} `json:"matchings"`
	Tracepoints []*struct {
		Location      coordinate `json:"location"`
		MatchingIndex *int       `json:"matchings_index"`
	} `json:"tracepoints"`
}

func (c *Client) matchChunk(ctx context.Context, samples []assessment.Sample, offset int, result *Result) error {
	coords := make([]string, len(samples))
	times := make([]string, len(samples))
	radii := make([]string, len(samples))
	for i, sample := range samples {
		coords[i] = strconv.FormatFloat(sample.Position.Lon, 'f', 6, 64) + "," +
			strconv.FormatFloat(sample.Position.Lat, 'f', 6, 64)
		times[i] = strconv.FormatInt(sample.At.Unix(), 10)
		radii[i] = c.accuracy
	}
	endpoint := c.endpoint
	endpoint.Path = strings.TrimRight(endpoint.Path, "/") + "/match/v1/driving/" + strings.Join(coords, ";")
	endpoint.RawPath = ""
	endpoint.RawQuery = url.Values{
		"timestamps": {strings.Join(times, ";")}, "radiuses": {strings.Join(radii, ";")},
		"geometries": {"geojson"}, "overview": {"full"}, "gaps": {"split"},
		"steps": {"false"}, "generate_hints": {"false"},
	}.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return err
	}
	res, err := c.httpClient.Do(req)
	if err != nil {
		// url.Error contains the GET URL and thus private GPS coordinates.
		if errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("OSRM request timed out")
		}
		return fmt.Errorf("OSRM request failed")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusBadRequest {
		return fmt.Errorf("OSRM returned HTTP %d", res.StatusCode)
	}
	const maxResponseBytes = 2 << 20
	body, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes+1))
	if err != nil || len(body) > maxResponseBytes {
		return fmt.Errorf("OSRM response unreadable or too large")
	}
	var data response
	if err := json.Unmarshal(body, &data); err != nil {
		return fmt.Errorf("invalid OSRM response")
	}
	if data.Code == "NoMatch" || data.Code == "NoSegment" {
		return nil
	}
	if res.StatusCode != http.StatusOK || data.Code != "Ok" {
		return fmt.Errorf("OSRM rejected match request (HTTP %d)", res.StatusCode)
	}
	return data.appendTo(result, offset, len(samples))
}

func (data response) appendTo(result *Result, offset, count int) error {
	if len(data.Tracepoints) != count || len(data.Matchings) == 0 || len(data.Matchings) > count/2 {
		return fmt.Errorf("invalid OSRM match response")
	}
	segments := make([]Segment, len(data.Matchings))
	geometryPoints := result.geometryPoints
	for i, match := range data.Matchings {
		geometryPoints += len(match.Geometry.Coordinates)
		if geometryPoints > maxGeometryPoints {
			return fmt.Errorf("OSRM geometry limit exceeded")
		}
		if match.Geometry.Type != "LineString" || len(match.Geometry.Coordinates) < 2 ||
			match.Confidence < 0 || match.Confidence > 1 {
			return fmt.Errorf("invalid OSRM geometry")
		}
		segment := Segment{Confidence: match.Confidence, FromIndex: -1}
		for _, coord := range match.Geometry.Coordinates {
			point, ok := coord.point()
			if !ok {
				return fmt.Errorf("invalid OSRM geometry coordinate")
			}
			segment.Geometry = append(segment.Geometry, point)
		}
		segments[i] = segment
	}
	points := make([]*geo.Point, count)
	for i, tracepoint := range data.Tracepoints {
		if tracepoint == nil {
			continue
		}
		point, ok := tracepoint.Location.point()
		index := tracepoint.MatchingIndex
		if !ok || index == nil || *index < 0 || *index >= len(segments) {
			return fmt.Errorf("invalid OSRM tracepoint")
		}
		segment := &segments[*index]
		if segment.FromIndex < 0 {
			segment.FromIndex = offset + i
		}
		segment.ToIndex = offset + i
		points[i] = &point
	}
	for _, segment := range segments {
		if segment.FromIndex < 0 || segment.ToIndex <= segment.FromIndex {
			return fmt.Errorf("OSRM geometry has fewer than two tracepoints")
		}
	}

	result.geometryPoints = geometryPoints
	result.Segments = append(result.Segments, segments...)
	for i, point := range points {
		if point != nil && result.Tracepoints[offset+i] == nil {
			result.Tracepoints[offset+i] = point
			result.Matched++
		}
	}
	return nil
}
