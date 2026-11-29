package infrastructure

import (
	ce "surgut-transit/pkg/errs"
)

type FetchBuildingsError struct {
	*ce.InfrastructureError
}

// NewFetchBuildingsError — здания не выгрузить из Overpass.
func NewFetchBuildingsError(cause error) *FetchBuildingsError {
	return &FetchBuildingsError{
		&ce.InfrastructureError{
			Code:    "buildings_fetch_failed",
			Message: "ошибка выгрузки зданий из OpenStreetMap",
			Cause:   cause,
		},
	}
}
