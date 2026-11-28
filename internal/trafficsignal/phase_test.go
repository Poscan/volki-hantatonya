package trafficsignal

import (
	"testing"
	"time"
)

func TestWaitUntilGreen(t *testing.T) {
	for _, test := range []struct {
		elapsed, wait time.Duration
	}{
		{0, 30 * time.Second},
		{29500 * time.Millisecond, 500 * time.Millisecond},
		{30 * time.Second, 0},
		{55999 * time.Millisecond, 0},
		{56 * time.Second, 34 * time.Second},
		{-500 * time.Millisecond, 30500 * time.Millisecond},
	} {
		at := time.Unix(-17, 0).Add(test.elapsed)
		got := WaitUntilGreen(at, 17)
		if got != test.wait || !Green(at.Add(got), 17) {
			t.Errorf("phase elapsed %v: wait %v, want %v", test.elapsed, got, test.wait)
		}
	}
}
