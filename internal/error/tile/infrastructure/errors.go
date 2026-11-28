package infrastructure

import (
	"errors"

	ce "surgut-transit/pkg/errs"
)

// ErrThrottled — сервер тайлов просит сбавить темп (429/403)
var ErrThrottled = errors.New("tile upstream throttled")

type UpstreamError struct {
	*ce.InfrastructureError
}

// NewUpstreamError — сервер тайлов не отдал тайл.
func NewUpstreamError(cause error) *UpstreamError {
	return &UpstreamError{
		&ce.InfrastructureError{
			Code:    "tile_upstream_failed",
			Message: "сервер тайлов не отдал тайл",
			Cause:   cause,
		},
	}
}
