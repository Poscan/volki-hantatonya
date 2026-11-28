package domain

import (
	"surgut-transit/pkg/apierror"
	ce "surgut-transit/pkg/errs"
)

type OutOfRangeError struct {
	*ce.DomainError
}

// NewOutOfRangeError — тайл вне масштабов или области карты.
func NewOutOfRangeError(coord string) *OutOfRangeError {
	return &OutOfRangeError{
		&ce.DomainError{
			Code:    "tile_out_of_range",
			Message: "тайл " + coord + " вне области карты",
		},
	}
}

func (e *OutOfRangeError) GetAPIError() *apierror.Error {
	return apierror.
		NotFound(e.Code).
		WithDetails(ce.ComputeErrorDetails(e)).
		WithCause(e)
}
