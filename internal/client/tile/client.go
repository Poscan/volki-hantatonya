// Package tile — клиент сервера растровых тайлов (по умолчанию tile.openstreetmap.org).
package tile

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	infra "surgut-transit/internal/error/tile/infrastructure"
	tilemodel "surgut-transit/internal/model/tile"
)

const (
	// maxTileBytes — тайл больше этого считается ошибкой сервера
	maxTileBytes = 2 << 20
	defaultTTL   = 7 * 24 * time.Hour
	// MinTTL — тайл кэшируется не меньше этого
	MinTTL = time.Hour
)

// Response — ответ сервера тайлов. NotModified — тайл не изменился с прошлой загрузки.
type Response struct {
	Data        []byte
	Meta        tilemodel.Meta
	NotModified bool
}

type Client struct {
	upstream  string
	userAgent string
	http      *http.Client
	now       func() time.Time
}

// NewClient — клиент по шаблону URL с {z}, {x}, {y}.
func NewClient(upstream, userAgent string, timeout time.Duration) *Client {
	return &Client{
		upstream:  upstream,
		userAgent: userAgent,
		http:      &http.Client{Timeout: timeout},
		now:       time.Now,
	}
}

// Fetch скачивает тайл. prev — метаданные закэшированного тайла для условного
// запроса (ETag, Last-Modified); nil — тайла в кэше нет.
func (c *Client) Fetch(ctx context.Context, t tilemodel.Coord, prev *tilemodel.Meta) (*Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url(t), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.userAgent)
	if prev != nil {
		if prev.ETag != "" {
			req.Header.Set("If-None-Match", prev.ETag)
		}
		if prev.LastModified != "" {
			req.Header.Set("If-Modified-Since", prev.LastModified)
		}
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, infra.NewUpstreamError(err)
	}
	defer func() { _ = resp.Body.Close() }()

	now := c.now()
	switch {
	case resp.StatusCode == http.StatusNotModified && prev != nil:
		meta := *prev
		meta.Expires = expiry(resp.Header, now)
		meta.FetchedAt = now

		return &Response{Meta: meta, NotModified: true}, nil
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusForbidden:
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))

		return nil, infra.NewUpstreamError(fmt.Errorf("%w: status %d", infra.ErrThrottled, resp.StatusCode))
	case resp.StatusCode != http.StatusOK:
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))

		return nil, infra.NewUpstreamError(fmt.Errorf("status %d", resp.StatusCode))
	}

	if ct := resp.Header.Get("Content-Type"); ct != "" && !strings.HasPrefix(ct, "image/") {
		return nil, infra.NewUpstreamError(fmt.Errorf("content type %q", ct))
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxTileBytes+1))
	if err != nil {
		return nil, infra.NewUpstreamError(fmt.Errorf("read: %w", err))
	}
	if len(data) == 0 || len(data) > maxTileBytes {
		return nil, infra.NewUpstreamError(fmt.Errorf("tile size %d", len(data)))
	}

	return &Response{
		Data: data,
		Meta: tilemodel.Meta{
			Expires:      expiry(resp.Header, now),
			ETag:         resp.Header.Get("ETag"),
			LastModified: resp.Header.Get("Last-Modified"),
			FetchedAt:    now,
		},
	}, nil
}

func (c *Client) url(t tilemodel.Coord) string {
	return strings.NewReplacer("{z}", strconv.Itoa(t.Z), "{x}", strconv.Itoa(t.X), "{y}", strconv.Itoa(t.Y)).Replace(c.upstream)
}

// expiry — срок годности по Cache-Control: max-age или Expires; по умолчанию
// неделя, не меньше MinTTL.
func expiry(h http.Header, now time.Time) time.Time {
	ttl := defaultTTL
	found := false
	for _, part := range strings.Split(strings.ToLower(h.Get("Cache-Control")), ",") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(part), "max-age="); ok {
			if sec, err := strconv.Atoi(strings.Trim(v, `"`)); err == nil {
				ttl = time.Duration(sec) * time.Second
				found = true
			}
		}
	}
	if !found {
		if exp, err := http.ParseTime(h.Get("Expires")); err == nil {
			ttl = exp.Sub(now)
		}
	}

	return now.Add(max(ttl, MinTTL))
}
