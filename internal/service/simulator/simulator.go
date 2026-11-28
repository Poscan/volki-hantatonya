// Package simulator двигает автобусы по маршрутам в реальном времени:
// разгон и торможение, скорость по классу улицы, стоянка на остановках.
package simulator

import (
	"context"
	"math"
	"math/rand/v2"
	"strconv"
	"sync"
	"time"

	"surgut-transit/internal/service"

	"github.com/rs/zerolog"

	routemodel "surgut-transit/internal/model/route"
	tripmodel "surgut-transit/internal/model/trip"
	vehiclemodel "surgut-transit/internal/model/vehicle"
	"surgut-transit/internal/service/traffic"
)

// Config — параметры эмуляции.
type Config struct {
	// Tick — шаг эмуляции и частота рассылки положений
	Tick time.Duration `yaml:"tick"`
	// SpeedFactor — ускорение времени: 1 — реальное время
	SpeedFactor float64 `yaml:"speed_factor"`
	// DwellMin, DwellMax — время стоянки на остановке
	DwellMin time.Duration `yaml:"dwell_min"`
	DwellMax time.Duration `yaml:"dwell_max"`
	// MaxSpeedKMH — потолок скорости автобуса
	MaxSpeedKMH float64 `yaml:"max_speed_kmh"`
	// Seed — зерно генератора: одинаковое зерно даёт одинаковые номера и движение
	Seed          uint64           `yaml:"seed"`
	RandomGPSGaps bool             `yaml:"random_gps_gaps"`
	HistoryDays   int              `yaml:"history_days"`
	StartAt       string           `yaml:"start_at"`
	Traffic       *traffic.Network `yaml:"-"`
}

func (c Config) withDefaults() Config {
	if c.Tick <= 0 {
		c.Tick = time.Second
	}
	if c.SpeedFactor <= 0 {
		c.SpeedFactor = 1
	}
	if c.DwellMin <= 0 {
		c.DwellMin = 10 * time.Second
	}
	if c.DwellMax < c.DwellMin {
		c.DwellMax = c.DwellMin + 15*time.Second
	}
	if c.MaxSpeedKMH <= 0 {
		c.MaxSpeedKMH = 60
	}

	return c
}

const (
	accelMS2 = 1.0 // разгон, м/с²
	brakeMS2 = 1.3 // служебное торможение, м/с²
	// stopApproachM — в пределах этого пробега до остановки считаем, что приехали
	stopApproachM = 0.5
)

type bus struct {
	state vehiclemodel.Vehicle
	route *routemodel.Route
	// temper — множитель скорости водителя, 0.85..1.1
	temper     float64
	dwellUntil time.Time
	gpsLoss    gpsLoss
	lastGPS    vehiclemodel.Vehicle
	trips      []tripState
}

// Simulator — эмуляция движения всех автобусов.
type Simulator struct {
	cfg    Config
	logger *zerolog.Logger
	rnd    *rand.Rand
	gps    *gpsOutages
	seed   uint64

	mu      sync.Mutex
	buses   []*bus
	history []tripmodel.Trip
	// simNow — время эмуляции: идёт быстрее реального при SpeedFactor > 1
	simNow time.Time

	subMu sync.Mutex
	subs  map[chan vehiclemodel.Snapshot]struct{}
	last  vehiclemodel.Snapshot
}

// New выпускает автобусы на линии: на каждом маршруте — равномерно по кольцу.
func New(cfg Config, routes service.RouteRepository, plateRegion string, logger *zerolog.Logger) *Simulator {
	cfg = cfg.withDefaults()
	seed := cfg.Seed
	if seed == 0 {
		seed = 42
	}
	s := &Simulator{
		cfg:    cfg,
		seed:   seed,
		logger: logger,
		rnd:    rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15)),
		subs:   map[chan vehiclemodel.Snapshot]struct{}{},
		simNow: time.Now(),
	}

	if cfg.StartAt != "" {
		if start, err := time.Parse(time.RFC3339Nano, cfg.StartAt); err == nil {
			s.simNow = start
		}
	}
	if cfg.RandomGPSGaps {
		s.gps = newGPSOutages(seed)
	}

	plates := newPlateGenerator(s.rnd, plateRegion)
	for _, r := range routes.FindAll() {
		for i := range r.Vehicles {
			start := r.Length() * float64(i) / float64(max(1, r.Vehicles))
			b := &bus{
				route:  r,
				temper: 0.85 + s.rnd.Float64()*0.25,
				state: vehiclemodel.Vehicle{
					ID:       r.ID + "-b" + strconv.Itoa(i+1),
					RouteID:  r.ID,
					Plate:    plates.next(),
					Distance: start,
					Status:   vehiclemodel.VehicleMoving,
					NextStop: nextStopIndex(r, start),
				},
			}
			s.place(b, s.simNow)
			s.buses = append(s.buses, b)
		}
	}
	s.publish(time.Now())

	return s
}

// Run двигает автобусы до отмены ctx.
func (s *Simulator) Run(ctx context.Context) {
	ticker := time.NewTicker(s.cfg.Tick)
	defer ticker.Stop()

	s.logger.Info().
		Str("code", "simulator_start").
		Int("vehicles", len(s.buses)).
		Dur("tick", s.cfg.Tick).
		Float64("speed_factor", s.cfg.SpeedFactor).
		Msg("Эмуляция движения автобусов запущена")

	for {
		select {
		case <-ctx.Done():
			s.closeSubscribers()

			return
		case now := <-ticker.C:
			s.Step(s.cfg.Tick.Seconds() * s.cfg.SpeedFactor)
			s.publish(now)
		}
	}
}

// Advance publishes a snapshot after one synchronous step in virtual time.
func (s *Simulator) Advance(dt time.Duration) vehiclemodel.Snapshot {
	s.Step(dt.Seconds())
	s.publish(time.Now())
	return s.CurrentSnapshot()
}

// Step продвигает эмуляцию на dt секунд времени эмуляции.
func (s *Simulator) Step(dt float64) {
	s.mu.Lock()
	defer s.mu.Unlock()

	start := s.simNow
	s.simNow = start.Add(time.Duration(dt * float64(time.Second)))
	for _, b := range s.buses {
		if len(b.route.Signals) == 0 && !s.cfg.Traffic.AffectsRoute(b.route.ID) {
			s.advance(b, dt, s.simNow)
			continue
		}
		// Recheck signals and segment speed limits between map frames.
		for from := start; from.Before(s.simNow); {
			at := from.Add(time.Second)
			if at.After(s.simNow) {
				at = s.simNow
			}
			s.advance(b, at.Sub(from).Seconds(), at)
			from = at
		}
	}
}

func (s *Simulator) advance(b *bus, dt float64, at time.Time) {
	r := b.route
	length := r.Length()
	if length <= 0 {
		return
	}

	if b.state.Status == vehiclemodel.VehicleAtStop {
		if at.Before(b.dwellUntil) {
			b.state.SpeedMS = 0
			s.place(b, at)

			return
		}
		b.state.Status = vehiclemodel.VehicleMoving
		b.state.NextStop = (b.state.NextStop + 1) % max(1, len(r.Stops))
	}

	// пробег до следующей остановки по кольцу
	toStop := math.Inf(1)
	if len(r.Stops) > 0 {
		toStop = r.Stops[b.state.NextStop].Distance - b.state.Distance
		if toStop < 0 {
			toStop += length
		}
	}

	toSignal, signalDistance := math.Inf(1), 0.0
	if len(r.Signals) > 0 {
		maxSpeed := max(s.cfg.MaxSpeedKMH/3.6, b.state.SpeedMS, 1.5)
		horizon := max(maxSpeed*dt+stopApproachM, maxSpeed*maxSpeed/(2*brakeMS2))
		toSignal, signalDistance = redSignalAhead(b, horizon, at)
	}

	segment := r.Line.Segment(b.state.Distance)
	roadLimit := math.Min(r.SegmentSpeedMS[segment]*b.temper, s.cfg.MaxSpeedKMH/3.6)
	factor := s.cfg.Traffic.Factor(r.ID, segment, at)
	limit := roadLimit * factor
	// Тормозим заранее перед ближайшей остановкой или светофором.
	toHalt := min(toStop, toSignal)
	limit = math.Min(limit, math.Sqrt(2*brakeMS2*math.Max(0, toHalt)))

	v := b.state.SpeedMS
	switch {
	case v < limit:
		v = math.Min(limit, v+accelMS2*dt)
	case v > limit:
		v = math.Max(limit, v-brakeMS2*2*dt)
	}
	// у самой остановки скорость по формуле стремится к нулю — даём доползти
	creep := 1.5
	if factor < 1 {
		creep = min(creep, roadLimit*factor)
	}
	v = math.Max(v, math.Min(creep, toHalt/dt))

	move := v * dt
	b.state.Status = vehiclemodel.VehicleMoving
	switch {
	case toSignal < toStop && move >= toSignal-stopApproachM:
		b.state.Status = vehiclemodel.VehicleAtSignal
		v = 0
	case move >= toStop-stopApproachM:
		move = toStop
		b.state.Status = vehiclemodel.VehicleAtStop
		dwell := s.cfg.DwellMin + time.Duration(s.rnd.Int64N(int64(s.cfg.DwellMax-s.cfg.DwellMin)+1))
		b.dwellUntil = b.scheduledDeparture(at.Add(dwell), s.meanDwell())
		v = 0
	}

	b.state.SpeedMS = v
	if b.state.Status == vehiclemodel.VehicleAtSignal {
		if signalDistance < b.state.Distance {
			b.state.Laps++
		}
		b.state.Distance = signalDistance
	} else {
		total := b.state.Distance + move
		if total >= length {
			b.state.Laps += int(total / length)
			total = math.Mod(total, length)
		}
		b.state.Distance = total
	}
	s.place(b, at)
}

func (s *Simulator) place(b *bus, at time.Time) {
	pos, bearing := b.route.Line.At(b.state.Distance)
	b.state.Position = pos
	if b.state.Status == vehiclemodel.VehicleMoving || b.state.Bearing == 0 {
		b.state.Bearing = bearing
	}
	b.state.UpdatedAt = at
}

// nextStopIndex — первая остановка не раньше пробега d.
func nextStopIndex(r *routemodel.Route, d float64) int {
	for i, st := range r.Stops {
		if st.Distance >= d {
			return i
		}
	}

	return 0
}

func (s *Simulator) publish(at time.Time) {
	s.mu.Lock()
	if s.gps != nil {
		s.gps.schedule(s.simNow, s.buses)
	}
	vehicles := make([]vehiclemodel.Vehicle, 0, len(s.buses))
	for _, b := range s.buses {
		v := b.state
		if s.gps != nil {
			v = b.gpsObservation(s.simNow)
		}
		s.recordTrip(b, v, s.simNow)
		v.UpdatedAt = at
		vehicles = append(vehicles, v)
	}
	snap := vehiclemodel.Snapshot{At: at, SimulationAt: s.simNow, Vehicles: vehicles}
	s.mu.Unlock()

	s.subMu.Lock()
	defer s.subMu.Unlock()

	s.last = snap
	for ch := range s.subs {
		// медленный подписчик получает самый свежий снимок, старый выбрасываем
		select {
		case ch <- snap:
		default:
			select {
			case <-ch:
			default:
			}
			ch <- snap
		}
	}
}

// CurrentSnapshot returns the last published positions and their simulation time.
func (s *Simulator) CurrentSnapshot() vehiclemodel.Snapshot {
	s.subMu.Lock()
	defer s.subMu.Unlock()

	return s.last
}

// Subscribe — канал снимков, начиная с текущего; cancel отписывает.
func (s *Simulator) Subscribe() (<-chan vehiclemodel.Snapshot, func()) {
	ch := make(chan vehiclemodel.Snapshot, 1)

	s.subMu.Lock()
	s.subs[ch] = struct{}{}
	ch <- s.last
	s.subMu.Unlock()

	var once sync.Once
	cancel := func() {
		once.Do(func() {
			s.subMu.Lock()
			defer s.subMu.Unlock()
			if _, ok := s.subs[ch]; ok {
				delete(s.subs, ch)
				close(ch)
			}
		})
	}

	return ch, cancel
}

func (s *Simulator) closeSubscribers() {
	s.subMu.Lock()
	defer s.subMu.Unlock()

	for ch := range s.subs {
		delete(s.subs, ch)
		close(ch)
	}
}

// Tick — шаг рассылки положений.
func (s *Simulator) Tick() time.Duration { return s.cfg.Tick }

// plateGenerator — госномера вида А123ВС 86 без повторов.
type plateGenerator struct {
	rnd    *rand.Rand
	region string
	used   map[string]bool
}

var plateLetters = []rune("АВЕКМНОРСТУХ")

func newPlateGenerator(rnd *rand.Rand, region string) *plateGenerator {
	if region == "" {
		region = "86"
	}

	return &plateGenerator{rnd: rnd, region: region, used: map[string]bool{}}
}

func (g *plateGenerator) next() string {
	for {
		l := func() string { return string(plateLetters[g.rnd.IntN(len(plateLetters))]) }
		plate := l() + strconv.Itoa(100+g.rnd.IntN(900)) + l() + l() + " " + g.region
		if !g.used[plate] {
			g.used[plate] = true

			return plate
		}
	}
}
