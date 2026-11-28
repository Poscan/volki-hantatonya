package http

import (
	"net/http/httptest"
	"testing"
)

func TestRequestedThreshold(t *testing.T) {
	cases := []struct {
		query string
		want  float64
		ok    bool
	}{
		{query: "", want: 0, ok: true},
		{query: "?thresholdM=150", want: 150, ok: true},
		{query: "?thresholdM=10", want: 10, ok: true},
		{query: "?thresholdM=1000", want: 1000, ok: true},
		{query: "?thresholdM=9", ok: false},
		{query: "?thresholdM=1001", ok: false},
		{query: "?thresholdM=abc", ok: false},
	}
	for _, c := range cases {
		request := httptest.NewRequest("GET", "/api/v1/simulation/trips/x"+c.query, nil)
		got, ok := requestedThreshold(request)
		if ok != c.ok || got != c.want {
			t.Errorf("%q: got %v, %v; want %v, %v", c.query, got, ok, c.want, c.ok)
		}
	}
}
