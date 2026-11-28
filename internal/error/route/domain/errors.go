package domain

import (
	"fmt"

	"surgut-transit/pkg/apierror"
	ce "surgut-transit/pkg/errs"
)

type RouteNotFoundError struct {
	*ce.DomainError
}

func NewRouteNotFoundError(id string) *RouteNotFoundError {
	return &RouteNotFoundError{
		&ce.DomainError{
			Code:    "route_not_found",
			Message: fmt.Sprintf("маршрут %s не найден", id),
		},
	}
}

func (e *RouteNotFoundError) GetAPIError() *apierror.Error {
	return apierror.
		NotFound(e.Code).
		WithDetails(ce.ComputeErrorDetails(e)).
		WithCause(e)
}
