package traffic

import (
	"math"
	"strings"
)

type roadEstimates struct {
	corridors map[string]*Profile
	classes   map[string]*Profile
}

func estimateRoads(catalog *Catalog) roadEstimates {
	var result roadEstimates
	if catalog == nil || catalog.Fallback == nil {
		return result
	}
	groups := make(map[string][]*Profile)
	for _, profile := range catalog.Profiles {
		if name := roadKey(profile.Road); name != "" {
			groups[name] = append(groups[name], profile)
		}
	}
	for key := range catalog.corridorAnchors {
		if len(groups[key]) == 0 {
			groups[key] = []*Profile{catalog.Fallback}
		}
	}
	result.corridors = make(map[string]*Profile, len(groups))
	for key, group := range groups {
		anchor := catalog.corridorAnchors[key]
		label := anchor.Label
		if label == "" {
			label = key
		}
		profile := medianProfile("synthetic_corridor:"+key, label, group)
		applyHistoricalAnchor(profile, anchor)
		result.corridors[key] = profile
	}
	// Unknown roads use class-level assumptions. These scale the pooled
	// survey curve; none of the class coefficients is a field measurement.
	result.classes = make(map[string]*Profile)
	for _, class := range []struct {
		key, label string
		weight     float64
	}{
		{"motorway", "Скоростная дорога", .68},
		{"trunk", "Магистраль", 1.20},
		{"primary", "Основная улица", 1},
		{"secondary", "Соединительная улица", .75},
	} {
		profile := *catalog.Fallback
		profile.ID = "synthetic_class:" + class.key
		profile.Label = class.label
		profile.Estimated = true
		for i := range Slots {
			profile.Weekday[i] = weightedLevel(profile.Weekday[i], class.weight)
			profile.Weekend[i] = weightedLevel(profile.Weekend[i], class.weight)
		}
		result.classes[class.key] = &profile
	}
	return result
}

func (e roadEstimates) profile(highway, name string) *Profile {
	class := strings.TrimSuffix(highway, "_link")
	switch class {
	case "motorway", "trunk", "primary", "secondary", "tertiary", "residential", "unclassified", "living_street":
		if profile := e.corridors[roadKey(name)]; profile != nil {
			return profile
		}
	}
	return e.classes[class]
}

func weightedLevel(level Level, weight float64) Level {
	return Level{Factor: math.Max(.12, 1-weight*(1-level.Factor)), Load: level.Load * weight}
}

func applyHistoricalAnchor(profile *Profile, anchor corridorAnchor) {
	if anchor.PeakRatio == 0 && anchor.MorningFlow == 0 {
		return
	}
	var peak Level
	var modelPeak float64
	for i, level := range profile.Weekday {
		if level.Load > peak.Load {
			peak = level
		}
		modelPeak = math.Max(modelPeak, level.Load*peakWeight(i, anchor))
	}
	if peak.Load == 0 || modelPeak == 0 {
		return
	}
	targetPeak := anchor.PeakRatio
	if targetPeak == 0 {
		targetPeak = peak.Load
	}
	// The archive uses 1/(1+a*q^4). Estimate a from its busiest weekday
	// slot, then use the new corridor load to evaluate the same curve.
	alpha := math.Max(.15, (1/peak.Factor-1)/fourthPower(peak.Load))
	weekdayScale, weekendScale := targetPeak/modelPeak, targetPeak/peak.Load
	for i := range Slots {
		weekday := profile.Weekday[i].Load * peakWeight(i, anchor) * weekdayScale
		weekend := profile.Weekend[i].Load * weekendScale
		profile.Weekday[i] = calibratedLevel(weekday, alpha)
		profile.Weekend[i] = calibratedLevel(weekend, alpha)
	}
}

func peakWeight(slot int, anchor corridorAnchor) float64 {
	if anchor.MorningFlow == 0 {
		return 1
	}
	hour := float64(slot*SlotMinutes) / 60
	morning := math.Max(0, 1-math.Abs(hour-8)/3)
	evening := math.Max(0, 1-math.Abs(hour-18)/3)
	maximum := math.Max(anchor.MorningFlow, anchor.EveningFlow)
	return 1 - morning*(1-anchor.MorningFlow/maximum) - evening*(1-anchor.EveningFlow/maximum)
}

func calibratedLevel(load, alpha float64) Level {
	return Level{Load: load, Factor: math.Max(.12, 1/(1+alpha*fourthPower(load)))}
}

func fourthPower(value float64) float64 {
	square := value * value
	return square * square
}
