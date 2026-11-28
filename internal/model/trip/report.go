package trip

import (
	"time"

	"surgut-transit/pkg/geo"
)

// StopResult — прибытие на остановку относительно плана.
type StopResult struct {
	Checkpoint
	Actual       *time.Time `json:"actual,omitempty"`
	DeltaSeconds int        `json:"deltaSeconds"`
	// Status — on_time / early / late / missed
	Status string `json:"status"`
}

// PlannedRoutePosition — проекция наблюдения на плановый путь.
type PlannedRoutePosition struct {
	Position geo.Point `json:"position"`
	// DistanceM — пробег от начала планового пути, м
	DistanceM float64 `json:"distanceM"`
	// SegmentIndex — индекс первой вершины отрезка; -1 для пути из одной точки
	SegmentIndex int `json:"segmentIndex"`
	// SampleIndex — индекс наблюдения
	SampleIndex int `json:"sampleIndex"`
}

// Deviation — сход с маршрута.
type Deviation struct {
	StartIndex      int                   `json:"startIndex"`
	EndIndex        int                   `json:"endIndex"`
	DurationSeconds int                   `json:"durationSeconds"`
	MaxDistanceM    float64               `json:"maxDistanceM"`
	Street          string                `json:"street,omitempty"`
	PlannedStart    *PlannedRoutePosition `json:"plannedStart,omitempty"`
	PlannedEnd      *PlannedRoutePosition `json:"plannedEnd,omitempty"`
	PlannedPeak     *PlannedRoutePosition `json:"plannedPeak,omitempty"`
	LeftRoute       *PlannedRoutePosition `json:"leftRoute,omitempty"`
	ReturnedToRoute *PlannedRoutePosition `json:"returnedToRoute,omitempty"`
}

// Gap — пропадание GPS: индексы наблюдений до и после разрыва.
type Gap struct {
	BeforeIndex int       `json:"beforeIndex"`
	AfterIndex  int       `json:"afterIndex"`
	From        time.Time `json:"from"`
	To          time.Time `json:"to"`
}

// Report — оценка рейса: остановки, сходы с маршрута, разрывы GPS и вердикт.
type Report struct {
	Passed              bool         `json:"passed"`
	Stops               []StopResult `json:"stops"`
	Visited             int          `json:"visited"`
	Deviations          []Deviation  `json:"deviations"`
	Gaps                []Gap        `json:"gaps"`
	ThresholdM          float64      `json:"thresholdM"`
	MinDeviationSeconds int          `json:"minDeviationSeconds"`
	EarlySeconds        int          `json:"earlySeconds"`
	LateSeconds         int          `json:"lateSeconds"`
	MinStopFraction     float64      `json:"minStopFraction"`
}

// TimedDeviation — сход с маршрута с временем начала и конца.
type TimedDeviation struct {
	Deviation
	StartedAt *time.Time `json:"startedAt,omitempty"`
	EndedAt   *time.Time `json:"endedAt,omitempty"`
}

// Assessment — отчёт со временем сходов с маршрута.
type Assessment struct {
	Report
	Deviations []TimedDeviation `json:"deviations"`
}

// TelemetryPoint — точка графиков аналитики: скорость и удаление от маршрута.
type TelemetryPoint struct {
	At        time.Time `json:"at"`
	Position  geo.Point `json:"position"`
	SpeedKMH  float64   `json:"speedKmh"`
	DistanceM float64   `json:"distanceM"`
	// GapBefore — перед точкой был разрыв GPS
	GapBefore bool `json:"gapBefore,omitempty"`
}

// Analytics — аналитика рейса для вкладки «Аналитика».
type Analytics struct {
	Summary
	PlannedAt       *time.Time       `json:"plannedAt,omitempty"`
	FirstObservedAt *time.Time       `json:"firstObservedAt,omitempty"`
	LastObservedAt  *time.Time       `json:"lastObservedAt,omitempty"`
	Report          Assessment       `json:"report"`
	Telemetry       []TelemetryPoint `json:"telemetry"`
	GPSOutages      []GPSOutage      `json:"gpsOutages"`
	PlannedEvents   []PlannedEvent   `json:"plannedEvents"`
	PlannedPath     []geo.Point      `json:"plannedPath"`
}
