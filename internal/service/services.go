package service

import (
	"time"

	tripmodel "surgut-transit/internal/model/trip"
	vehiclemodel "surgut-transit/internal/model/vehicle"
)

// Simulator — эмуляция движения автобусов.
type Simulator interface {
	// CurrentSnapshot — последний разосланный снимок положений
	CurrentSnapshot() vehiclemodel.Snapshot
	// Subscribe — канал снимков, начиная с текущего; cancel отписывает
	Subscribe() (<-chan vehiclemodel.Snapshot, func())
	// Tick — шаг рассылки положений
	Tick() time.Duration
	// Trips — записанные рейсы
	Trips() []tripmodel.Summary
	// Trip — рейс с планом и наблюдениями; false, если его нет
	Trip(id string) (tripmodel.Trip, bool)
}
