package domain

import (
	"surgut-transit/pkg/apierror"
	ce "surgut-transit/pkg/errs"
)

type PlanRejectedError struct {
	*ce.DomainError
}

// NewPlanRejectedError — рейс по выбранным остановкам не построить; message
// объясняет пользователю, что поправить.
func NewPlanRejectedError(message string) *PlanRejectedError {
	return &PlanRejectedError{
		&ce.DomainError{
			Code:    "plan_rejected",
			Message: message,
		},
	}
}

type TurnRestrictionsUnavailableError struct {
	*ce.DomainError
}

// NewTurnRestrictionsUnavailableError — в снимке OSM нет запретов поворотов:
// без них путь мог бы нарушать ПДД.
func NewTurnRestrictionsUnavailableError() *TurnRestrictionsUnavailableError {
	return &TurnRestrictionsUnavailableError{
		&ce.DomainError{
			Code:    "turn_restrictions_unavailable",
			Message: "В текущем снимке OSM нет данных о запретах поворотов.",
		},
	}
}

func (e *TurnRestrictionsUnavailableError) GetAPIError() *apierror.Error {
	return apierror.
		FailedPrecondition(e.Code).
		WithDetails(ce.ComputeErrorDetails(e)).
		WithCause(e)
}
