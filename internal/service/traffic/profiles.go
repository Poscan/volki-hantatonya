// Package traffic evaluates daily profiles independently of road geometry.
package traffic

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"
	"time"
	_ "time/tzdata"
)

const (
	SlotMinutes = 15
	Slots       = 24 * 60 / SlotMinutes
	Timezone    = "Asia/Yekaterinburg"
	FallbackID  = "synthetic_arterial"
	halfHour    = 30
)

var localTime = func() *time.Location {
	location, err := time.LoadLocation(Timezone)
	if err != nil {
		panic(err)
	}
	return location
}()

type Config struct {
	Enabled           bool    `yaml:"enabled"`
	Influence         float64 `yaml:"influence" json:"influence"`
	SyntheticFallback bool    `yaml:"synthetic_fallback" json:"syntheticFallback"`
	ProfilesPath      string  `yaml:"profiles_path"`
	BindingsPath      string  `yaml:"bindings_path"`
}

func (c Config) Validate() error {
	if math.IsNaN(c.Influence) || math.IsInf(c.Influence, 0) || c.Influence < 0 {
		return fmt.Errorf("traffic influence must be finite and nonnegative")
	}
	if c.Enabled && c.ProfilesPath == "" {
		return fmt.Errorf("traffic profiles_path is required")
	}
	return nil
}

type Level struct {
	Factor float64 `json:"speed_factor"`
	Load   float64 `json:"load_ratio"`
}
type Day [Slots]Level

type Profile struct {
	ID                string `json:"profile_id"`
	Road              string `json:"road_name_key"`
	Cross             string `json:"cross_street_key"`
	Label             string `json:"label"`
	Weekday           Day    `json:"weekday"`
	Weekend           Day    `json:"weekend"`
	Estimated         bool   `json:"estimated,omitempty"`
	SourceSlotMinutes int    `json:"source_slot_minutes,omitempty"`
}

type Catalog struct {
	Profiles        map[string]*Profile
	Kind            string
	Fallback        *Profile
	corridorAnchors map[string]corridorAnchor
}

type corridorAnchor struct {
	Road        string  `json:"road_name_key"`
	Label       string  `json:"label"`
	PeakRatio   float64 `json:"weekday_peak_load_ratio"`
	MorningFlow float64 `json:"morning_vehicles_per_hour"`
	EveningFlow float64 `json:"evening_vehicles_per_hour"`
}

type slot struct {
	Index  *int     `json:"slot"`
	Time   string   `json:"time"`
	Factor *float64 `json:"speed_factor"`
	Load   *float64 `json:"load_ratio"`
}

func LoadProfiles(reader io.Reader) (*Catalog, error) {
	var source struct {
		Metadata struct {
			Timezone        string           `json:"timezone"`
			SlotMinutes     int              `json:"slot_minutes"`
			Kind            string           `json:"data_kind"`
			CorridorAnchors []corridorAnchor `json:"corridor_peak_anchors"`
		} `json:"metadata"`
		Profiles []struct {
			ID     string `json:"profile_id"`
			Road   string `json:"road_name_key"`
			Cross  string `json:"cross_street_key"`
			Survey struct {
				Label string `json:"road_label"`
			} `json:"survey"`
			Days map[string][]slot `json:"days"`
		} `json:"profiles"`
	}
	if err := json.NewDecoder(reader).Decode(&source); err != nil {
		return nil, err
	}
	cadence := source.Metadata.SlotMinutes
	if source.Metadata.Timezone != Timezone || (cadence != SlotMinutes && cadence != halfHour) || len(source.Profiles) == 0 {
		return nil, fmt.Errorf("traffic dataset requires nonempty profiles, timezone %s and %d- or %d-minute slots", Timezone, SlotMinutes, halfHour)
	}
	catalog := &Catalog{
		Profiles: make(map[string]*Profile, len(source.Profiles)), Kind: source.Metadata.Kind,
		corridorAnchors: make(map[string]corridorAnchor, len(source.Metadata.CorridorAnchors)),
	}
	for _, anchor := range source.Metadata.CorridorAnchors {
		key := roadKey(anchor.Road)
		if _, duplicate := catalog.corridorAnchors[key]; duplicate || key == "" || anchor.PeakRatio < 0 ||
			anchor.MorningFlow < 0 || anchor.EveningFlow < 0 || (anchor.MorningFlow == 0) != (anchor.EveningFlow == 0) ||
			(anchor.PeakRatio == 0 && anchor.MorningFlow == 0) {
			return nil, fmt.Errorf("invalid or duplicate corridor traffic anchor %q", anchor.Road)
		}
		catalog.corridorAnchors[key] = anchor
	}
	profiles := make([]*Profile, 0, len(source.Profiles))
	for _, entry := range source.Profiles {
		if entry.ID == "" || entry.ID == FallbackID || strings.HasPrefix(entry.ID, "synthetic_class:") ||
			strings.HasPrefix(entry.ID, "synthetic_corridor:") || catalog.Profiles[entry.ID] != nil {
			return nil, fmt.Errorf("invalid or duplicate traffic profile %q", entry.ID)
		}
		weekday, err := loadDay(entry.Days["weekday"], cadence)
		if err != nil {
			return nil, fmt.Errorf("%s weekday: %w", entry.ID, err)
		}
		weekend, err := loadDay(entry.Days["weekend"], cadence)
		if err != nil {
			return nil, fmt.Errorf("%s weekend: %w", entry.ID, err)
		}
		profile := &Profile{
			ID: entry.ID, Road: entry.Road, Cross: entry.Cross, Label: entry.Survey.Label,
			Weekday: weekday, Weekend: weekend, SourceSlotMinutes: cadence,
		}
		catalog.Profiles[entry.ID] = profile
		profiles = append(profiles, profile)
	}
	catalog.Fallback = medianProfile(FallbackID, "Расчётный профиль магистралей", profiles)
	return catalog, nil
}

func loadDay(slots []slot, cadence int) (Day, error) {
	var day Day
	stride := cadence / SlotMinutes
	sourceSlots := Slots / stride
	if len(slots) != sourceSlots {
		return day, fmt.Errorf("expected %d intervals, got %d", sourceSlots, len(slots))
	}
	var seen [Slots]bool
	for _, s := range slots {
		if s.Index == nil || *s.Index < 0 || *s.Index >= sourceSlots || seen[*s.Index] ||
			s.Factor == nil || *s.Factor <= 0 || *s.Factor > 1 || s.Load == nil || *s.Load < 0 {
			return day, fmt.Errorf("invalid or duplicate interval at %q", s.Time)
		}
		i := *s.Index
		minutes := i * cadence
		if s.Time != fmt.Sprintf("%02d:%02d", minutes/60, minutes%60) {
			return day, fmt.Errorf("wrong time for interval %d: %q", i, s.Time)
		}
		seen[i] = true
		day[i*stride] = Level{Factor: *s.Factor, Load: *s.Load}
	}
	if cadence == halfHour {
		for i := 1; i < Slots; i += 2 {
			day[i] = blend(day[i-1], day[(i+1)%Slots], .5)
		}
	}
	return day, nil
}

func medianProfile(id, label string, profiles []*Profile) *Profile {
	fallback := &Profile{ID: id, Label: label, Estimated: true, SourceSlotMinutes: profiles[0].SourceSlotMinutes}
	factors, loads := make([]float64, len(profiles)), make([]float64, len(profiles))
	median := func(values []float64) float64 {
		slices.Sort(values)
		return (values[(len(values)-1)/2] + values[len(values)/2]) / 2
	}
	for i := range Slots {
		for _, weekend := range []bool{false, true} {
			for j, profile := range profiles {
				level := profile.level(i, weekend)
				factors[j], loads[j] = level.Factor, level.Load
			}
			level := Level{Factor: median(factors), Load: median(loads)}
			if weekend {
				fallback.Weekend[i] = level
			} else {
				fallback.Weekday[i] = level
			}
		}
	}
	return fallback
}

type Clock struct {
	slot                 int
	weekend, nextWeekend bool
	fraction             float64
}

func At(at time.Time) Clock {
	t := at.In(localTime)
	minutes := t.Hour()*60 + t.Minute()
	day := t.Weekday()
	return Clock{
		slot:    minutes / SlotMinutes,
		weekend: isWeekend(day), nextWeekend: isWeekend((day + 1) % 7),
		fraction: (float64(minutes%SlotMinutes)*60 + float64(t.Second()) + float64(t.Nanosecond())/1e9) / (SlotMinutes * 60),
	}
}

func isWeekend(day time.Weekday) bool { return day == time.Saturday || day == time.Sunday }

func (p *Profile) level(slot int, weekend bool) Level {
	if weekend {
		return p.Weekend[slot]
	}
	return p.Weekday[slot]
}

func (clock Clock) Interpolate(p *Profile) Level {
	if p == nil {
		return Level{Factor: 1}
	}
	if p.SourceSlotMinutes == halfHour && clock.slot >= Slots-2 {
		// At 23:45 the interpolation endpoint is midnight of the actual
		// following day, which differs across Friday and Sunday.
		fraction := (float64(clock.slot-(Slots-2)) + clock.fraction) / 2
		return blend(p.level(Slots-2, clock.weekend), p.level(0, clock.nextWeekend), fraction)
	}
	a := p.level(clock.slot, clock.weekend)
	b := p.level((clock.slot+1)%Slots, clock.weekend)
	if clock.slot == Slots-1 {
		b = p.level(0, clock.nextWeekend)
	}
	return blend(a, b, clock.fraction)
}

func blend(a, b Level, fraction float64) Level {
	return Level{Factor: a.Factor + (b.Factor-a.Factor)*fraction, Load: a.Load + (b.Load-a.Load)*fraction}
}

func EffectiveFactor(factor, influence float64) float64 {
	return math.Max(.05, 1-(1-factor)*influence)
}
