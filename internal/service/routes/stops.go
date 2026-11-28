package routes

import (
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"surgut-transit/internal/model"
	"surgut-transit/pkg/geo"
	"surgut-transit/pkg/osm"
)

const earthRadiusM = 6371008.8

// sameNameGapM — соседние остановки с одинаковым (с точностью до опечатки)
// названием ближе этого — одна остановка, размеченная в OSM дважды
const sameNameGapM = 300

// candidate — остановка OSM, спроецированная на линию маршрута.
type candidate struct {
	stop     osm.Stop
	distance float64 // пробег до проекции, м
	offset   float64 // расстояние от линии, м
}

// matchStops отмечает на маршруте реальные остановки OSM: те, что стоят
// у линии маршрута (не дальше MaxStopOffsetM) по правую сторону движения
// (в России правостороннее движение; остановка на самой дороге подходит
// для обоих направлений). Если кольцо проходит мимо остановки несколько
// раз, она попадает на маршрут для каждого подходящего прохода.
func matchStops(r *model.Route, stops []osm.Stop, opts Options) []model.Stop {
	pts := r.Line.Points
	if len(pts) < 2 || len(stops) == 0 {
		return nil
	}
	bbox := lineBBox(pts, opts.MaxStopOffsetM)

	var found []candidate
	for _, st := range stops {
		p := geo.Point{Lat: st.Lat, Lon: st.Lon}
		if !bbox.Contains(p) {
			continue
		}
		found = append(found, project(r, st, p, opts)...)
	}
	sort.Slice(found, func(i, j int) bool { return found[i].distance < found[j].distance })

	merged := mergeSameName(mergeClose(found, r.Length(), opts.MinStopGapM), sameNameGapM)

	out := make([]model.Stop, 0, len(merged))
	ids := map[string]int{}
	for _, c := range merged {
		id := r.ID + "-osm" + strconv.FormatInt(c.stop.ID, 10)
		ids[id]++
		if n := ids[id]; n > 1 {
			id += "-" + strconv.Itoa(n)
		}
		name := c.stop.Name
		if name == "" {
			if street := streetAt(r, c.distance); street != "" {
				name = "Остановка (" + street + ")"
			} else {
				name = "Остановка без названия"
			}
		}
		out = append(out, model.Stop{
			ID:       id,
			Name:     name,
			Position: geo.Point{Lat: c.stop.Lat, Lon: c.stop.Lon},
			Distance: c.distance,
		})
	}

	return out
}

// project находит проходы маршрута мимо остановки: подряд идущие отрезки,
// до которых не дальше MaxStopOffsetM, и на каждом проходе — ближайшую проекцию.
func project(r *model.Route, st osm.Stop, p geo.Point, opts Options) []candidate {
	pts := r.Line.Points
	var out []candidate
	var best *candidate
	lastHit := -math.MaxFloat64

	for i := 0; i+1 < len(pts); i++ {
		t, offset, side := toSegment(pts[i], pts[i+1], p)
		if offset > opts.MaxStopOffsetM {
			continue
		}
		// стоит слева от направления движения — это остановка встречного направления
		if offset > opts.OnRoadOffsetM && side > 0 {
			continue
		}
		d := r.Line.Cum[i] + t*(r.Line.Cum[i+1]-r.Line.Cum[i])
		// далеко от прошлого попадания по пробегу — это новый проход мимо остановки
		if best != nil && d-lastHit > 2*opts.MaxStopOffsetM+opts.MinStopGapM {
			out = append(out, *best)
			best = nil
		}
		lastHit = d
		if best == nil || offset < best.offset {
			best = &candidate{stop: st, distance: d, offset: offset}
		}
	}
	if best != nil {
		out = append(out, *best)
	}

	return out
}

// toSegment — проекция p на отрезок a→b в локальной плоской системе:
// доля t ∈ [0,1], расстояние до отрезка, м, и сторона (>0 слева, <0 справа).
func toSegment(a, b, p geo.Point) (t, offset, side float64) {
	k := math.Cos(a.Lat * math.Pi / 180)
	toXY := func(q geo.Point) (float64, float64) {
		return (q.Lon - a.Lon) * math.Pi / 180 * earthRadiusM * k, (q.Lat - a.Lat) * math.Pi / 180 * earthRadiusM
	}
	bx, by := toXY(b)
	px, py := toXY(p)

	if l2 := bx*bx + by*by; l2 > 0 {
		t = math.Max(0, math.Min(1, (px*bx+py*by)/l2))
	}
	dx, dy := px-t*bx, py-t*by

	return t, math.Hypot(dx, dy), bx*py - by*px
}

// mergeClose оставляет одну остановку из стоящих ближе minGap по пробегу
// (с учётом стыка кольца): платформу предпочитаем stop_position, именованную —
// безымянной, ближнюю к дороге — дальней.
func mergeClose(cs []candidate, length, minGap float64) []candidate {
	var out []candidate
	for _, c := range cs {
		if n := len(out); n > 0 && c.distance-out[n-1].distance < minGap {
			if better(c, out[n-1]) {
				out[n-1] = c
			}

			continue
		}
		out = append(out, c)
	}
	for len(out) > 1 {
		first, last := out[0], out[len(out)-1]
		if first.distance+length-last.distance >= minGap {
			break
		}
		if better(last, first) {
			out[0] = last
		}
		out = out[:len(out)-1]
	}

	return out
}

// mergeSameName сливает идущие подряд остановки с почти одинаковым названием
// ближе gap по пробегу («Агенство» и «Агентство воздушных сообщений»).
func mergeSameName(cs []candidate, gap float64) []candidate {
	var out []candidate
	for _, c := range cs {
		if n := len(out); n > 0 && c.distance-out[n-1].distance < gap && similarNames(c.stop.Name, out[n-1].stop.Name) {
			if better(c, out[n-1]) {
				out[n-1] = c
			}

			continue
		}
		out = append(out, c)
	}

	return out
}

// similarNames — названия совпадают без учёта регистра, пунктуации и одной-двух опечаток.
func similarNames(a, b string) bool {
	na, nb := normalizeName(a), normalizeName(b)
	if len(na) == 0 || len(nb) == 0 {
		return false
	}

	return levenshtein(na, nb) <= 2
}

func normalizeName(s string) []rune {
	var out []rune
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if r == 'ё' {
				r = 'е'
			}
			out = append(out, r)
		}
	}

	return out
}

func levenshtein(a, b []rune) int {
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}

	return prev[len(b)]
}

func better(a, b candidate) bool {
	if a.stop.Kind != b.stop.Kind {
		return a.stop.Kind == osm.StopPlatform
	}
	if (a.stop.Name == "") != (b.stop.Name == "") {
		return a.stop.Name != ""
	}

	return a.offset < b.offset
}

// lineBBox — рамка линии с запасом marginM: быстрый отсев далёких остановок.
func lineBBox(pts []geo.Point, marginM float64) geo.BBox {
	b := geo.BBox{South: pts[0].Lat, North: pts[0].Lat, West: pts[0].Lon, East: pts[0].Lon}
	for _, p := range pts {
		b.South, b.North = math.Min(b.South, p.Lat), math.Max(b.North, p.Lat)
		b.West, b.East = math.Min(b.West, p.Lon), math.Max(b.East, p.Lon)
	}
	dLat := marginM / earthRadiusM * 180 / math.Pi
	dLon := dLat / math.Cos(b.South*math.Pi/180)

	return geo.BBox{South: b.South - dLat, North: b.North + dLat, West: b.West - dLon, East: b.East + dLon}
}
