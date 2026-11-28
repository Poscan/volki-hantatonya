package domain

import (
	"fmt"

	"surgut-transit/pkg/apierror"
	ce "surgut-transit/pkg/errs"
)

type TripNotFoundError struct {
	*ce.DomainError
}

// NewTripNotFoundError — рейса нет: он не записывался или уже вытеснен новыми.
func NewTripNotFoundError(id string) *TripNotFoundError {
	return &TripNotFoundError{
		&ce.DomainError{
			Code:    "trip_not_found",
			Message: fmt.Sprintf("рейс симуляции %s не найден", id),
		},
	}
}

func (e *TripNotFoundError) GetAPIError() *apierror.Error {
	return apierror.
		NotFound(e.Code).
		WithDetails(ce.ComputeErrorDetails(e)).
		WithCause(e)
}
