package osm

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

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

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}

	return s[:n] + "…"
}
