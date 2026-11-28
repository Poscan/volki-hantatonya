package route

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/rs/zerolog"

	"surgut-transit/internal/algo/roadnet"
	"surgut-transit/internal/client/osm"
	routemodel "surgut-transit/internal/model/route"
	"surgut-transit/pkg/geo"
)

// OSMOptions — какие маршруты OSM брать и как их выпускать.
type OSMOptions struct {
	// Refs — номера маршрутов; пусто — все найденные
	Refs []string
	// VehiclesPerRoute — автобусов на маршрут; 0 — 3
	VehiclesPerRoute int
}

const (
	// guideStepM — шаг опорных точек вдоль геометрии маршрута OSM
	guideStepM = 200
	// snapRadiusM — опорная точка привязывается к узлу графа не дальше этого
	snapRadiusM = 60
	// snapBearingDeg — допустимое расхождение направления улицы и маршрута
	snapBearingDeg = 50
	// closedGapM — начало и конец направления ближе этого — маршрут уже кольцевой
	closedGapM = 300
	// minRouteStops — маршрут с меньшим числом остановок не выпускается
	minRouteStops = 2
)

var palette = []string{"#e53935", "#1e88e5", "#43a047", "#fb8c00", "#8e24aa", "#00897b", "#6d4c41", "#3949ab", "#c0ca33", "#d81b60"}

var hexColour = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// guidePoint — опорная точка пути с направлением движения.
type guidePoint struct {
	p       geo.Point
	bearing float64
}

// BuildFromOSM строит кольцевые маршруты по реальным автобусным маршрутам OSM.
// Направления одного номера (relation с одинаковым ref) склеиваются в кольцо:
// туда по одному, обратно по другому. Если в OSM записано только одно
// направление, обратно автобус едет по тем же улицам в обратную сторону.
// Путь следует геометрии OSM: опорные точки через ~200 м привязываются
// к узлам графа с учётом направления движения, разрывы в данных
// достраиваются кратчайшим путём.
func BuildFromOSM(g *roadnet.Graph, rels []osm.Route, stops []osm.Stop, osmOpts OSMOptions, opts Options, logger *zerolog.Logger) []*routemodel.Route {
	vehicles := osmOpts.VehiclesPerRoute
	if vehicles <= 0 {
		vehicles = 3
	}
	wanted := map[string]bool{}
	for _, ref := range osmOpts.Refs {
		wanted[strings.TrimSpace(ref)] = true
	}

	groups := map[string][]osm.Route{}
	for _, rel := range rels {
		ref := rel.Ref
		if ref == "" {
			ref = "rel" + strconv.FormatInt(rel.ID, 10)
		}
		if len(wanted) > 0 && !wanted[ref] {
			continue
		}
		groups[ref] = append(groups[ref], rel)
	}
	refs := make([]string, 0, len(groups))
	for ref := range groups {
		refs = append(refs, ref)
	}
	sort.Slice(refs, func(i, j int) bool { return refLess(refs[i], refs[j]) })

	var out []*routemodel.Route
	for i, ref := range refs {
		route, err := buildOSMRoute(g, ref, groups[ref], stops, opts)
		if err != nil {
			logger.Warn().Err(err).Str("code", "osm_route_skipped").Str("route", ref).
				Msg("Маршрут OSM: не удалось построить, пропущен")

			continue
		}
		if !hexColour.MatchString(route.Color) {
			route.Color = palette[i%len(palette)]
		}
		route.Vehicles = vehicles
		out = append(out, route)
	}

	return out
}

func buildOSMRoute(g *roadnet.Graph, ref string, rels []osm.Route, stops []osm.Stop, opts Options) (*routemodel.Route, error) {
	// направлений бывает больше двух (укороченные рейсы): берём два самых длинных
	sort.Slice(rels, func(i, j int) bool { return geometryLength(rels[i]) > geometryLength(rels[j]) })
	if len(rels) > 2 {
		rels = rels[:2]
	}

	pieces := orient(dropStrays(rels[0].Ways))
	switch {
	case len(rels) == 2:
		pieces = append(pieces, orient(dropStrays(rels[1].Ways))...)
	case !isClosed(pieces):
		pieces = append(pieces, reversed(pieces)...)
	}

	route, err := routeAlong(g, pieces)
	if err != nil {
		return nil, err
	}
	route.ID = "osm-" + strconv.FormatInt(rels[0].ID, 10)
	route.Number = ref
	route.Color = rels[0].Colour
	route.Stops = matchStops(route, stops, opts)
	if len(route.Stops) < minRouteStops {
		return nil, fmt.Errorf("на разрешённых дорогах только %d остановок", len(route.Stops))
	}
	route.Name = osmRouteName(rels)
	if route.Name == "" {
		route.Name = routeName(route)
	}

	return route, nil
}

// routeAlong — кольцевой путь по графу вдоль линий pieces.
func routeAlong(g *roadnet.Graph, pieces [][]geo.Point) (*routemodel.Route, error) {
	nodes := snapGuide(g, sample(pieces))
	if len(nodes) > 1 && nodes[0] == nodes[len(nodes)-1] {
		nodes = nodes[:len(nodes)-1]
	}
	path, err := assembleRing(g, nodes, true)
	if err != nil {
		return nil, err
	}
	if len(path.points) < 2 {
		return nil, fmt.Errorf("пустой путь по разрешённым дорогам")
	}

	return &routemodel.Route{
		Line:           geo.NewPolyline(path.points),
		SegmentSpeedMS: path.speeds,
		SegmentStreet:  path.streets,
		SegmentRoads:   path.roads,
	}, nil
}

// dropStrays убирает короткие линии, оторванные от соседей по списку relation:
// это ошибки разметки (случайно добавленный кусок соседней улицы), из-за них
// путь делает крюк, а маршрут перестаёт выглядеть кольцевым.
func dropStrays(ways [][]geo.Point) [][]geo.Point {
	const strayLenM, strayGapM = 300, 300
	gap := func(a, b []geo.Point) float64 {
		best := math.MaxFloat64
		for _, x := range []geo.Point{a[0], a[len(a)-1]} {
			for _, y := range []geo.Point{b[0], b[len(b)-1]} {
				best = math.Min(best, geo.Distance(x, y))
			}
		}

		return best
	}

	out := make([][]geo.Point, 0, len(ways))
	for i, w := range ways {
		if len(ways) > 2 && geo.NewPolyline(w).Length() < strayLenM {
			prevFar := i == 0 || gap(ways[i-1], w) > strayGapM
			nextFar := i == len(ways)-1 || gap(w, ways[i+1]) > strayGapM
			if prevFar && nextFar {
				continue
			}
		}
		out = append(out, w)
	}

	return out
}

// orient разворачивает линии relation так, чтобы каждая начиналась там,
// где закончилась предыдущая (в OSM линии пути могут быть записаны в любую сторону).
func orient(ways [][]geo.Point) [][]geo.Point {
	out := make([][]geo.Point, 0, len(ways))
	for i, w := range ways {
		line := append([]geo.Point(nil), w...)
		switch {
		case i == 0 && len(ways) > 1:
			// первую линию ставим концом к ближайшему концу второй
			next := ways[1]
			endGap := math.Min(geo.Distance(line[len(line)-1], next[0]), geo.Distance(line[len(line)-1], next[len(next)-1]))
			startGap := math.Min(geo.Distance(line[0], next[0]), geo.Distance(line[0], next[len(next)-1]))
			if startGap < endGap {
				reverse(line)
			}
		case i > 0:
			prev := out[len(out)-1]
			end := prev[len(prev)-1]
			if geo.Distance(end, line[len(line)-1]) < geo.Distance(end, line[0]) {
				reverse(line)
			}
		}
		out = append(out, line)
	}

	return out
}

func isClosed(pieces [][]geo.Point) bool {
	first, last := pieces[0][0], pieces[len(pieces)-1]

	return geo.Distance(first, last[len(last)-1]) < closedGapM
}

// reversed — те же линии в обратном порядке и направлении: путь обратно.
func reversed(pieces [][]geo.Point) [][]geo.Point {
	out := make([][]geo.Point, 0, len(pieces))
	for i := len(pieces) - 1; i >= 0; i-- {
		line := append([]geo.Point(nil), pieces[i]...)
		reverse(line)
		out = append(out, line)
	}

	return out
}

func reverse(line []geo.Point) {
	for i, j := 0, len(line)-1; i < j; i, j = i+1, j-1 {
		line[i], line[j] = line[j], line[i]
	}
}

// sample — опорные точки по каждой линии через guideStepM, включая концы.
// Промежутки между линиями (разрывы в данных OSM) не сэмплируются: их
// достраивает кратчайший путь.
func sample(pieces [][]geo.Point) []guidePoint {
	var out []guidePoint
	for _, line := range pieces {
		pl := geo.NewPolyline(line)
		length := pl.Length()
		if length == 0 {
			continue
		}
		for d := 0.0; d < length; d += guideStepM {
			p, b := pl.At(d)
			out = append(out, guidePoint{p: p, bearing: b})
		}
		p, b := pl.At(length)
		out = append(out, guidePoint{p: p, bearing: b})
	}

	return out
}

// snapGuide привязывает опорные точки к узлам графа: ближайший узел
// не дальше snapRadiusM, из которого выходит улица в сторону движения.
// Так на дорогах с разделёнными проезжими частями точка попадает на свою
// сторону. Точки без подходящего узла пропускаются.
func snapGuide(g *roadnet.Graph, guide []guidePoint) []int32 {
	var nodes []int32
	for _, gp := range guide {
		node := snapDirected(g, gp)
		if node < 0 {
			continue
		}
		if len(nodes) == 0 || nodes[len(nodes)-1] != node {
			nodes = append(nodes, node)
		}
	}

	return nodes
}

func snapDirected(g *roadnet.Graph, gp guidePoint) int32 {
	dLat := snapRadiusM / earthRadiusM * 180 / math.Pi
	dLon := dLat / math.Cos(gp.p.Lat*math.Pi/180)

	best, bestDist := int32(-1), math.MaxFloat64
	for i, p := range g.Points {
		if math.Abs(p.Lat-gp.p.Lat) > dLat || math.Abs(p.Lon-gp.p.Lon) > dLon {
			continue
		}
		d := geo.Distance(p, gp.p)
		if d > snapRadiusM || d >= bestDist {
			continue
		}
		for _, e := range g.Out[i] {
			if angleDiff(geo.Bearing(p, g.Points[e.To]), gp.bearing) <= snapBearingDeg {
				best, bestDist = int32(i), d

				break
			}
		}
	}

	return best
}

func angleDiff(a, b float64) float64 {
	d := math.Mod(math.Abs(a-b), 360)
	if d > 180 {
		d = 360 - d
	}

	return d
}

func geometryLength(r osm.Route) float64 {
	var total float64
	for _, w := range r.Ways {
		total += geo.NewPolyline(w).Length()
	}

	return total
}

// osmRouteName — «от — до» из тегов OSM; если их нет — name без префикса.
func osmRouteName(rels []osm.Route) string {
	r := rels[0]
	if r.From != "" && r.To != "" {
		return r.From + " — " + r.To
	}
	name := r.Name
	if i := strings.Index(name, ":"); i >= 0 {
		name = strings.TrimSpace(name[i+1:])
	}
	name = strings.ReplaceAll(name, "=>", "—")
	name = strings.ReplaceAll(name, "->", "—")
	if name == r.Ref {
		return ""
	}

	return name
}

// refLess сортирует номера маршрутов по-человечески: 2 < 10 < 10а.
func refLess(a, b string) bool {
	na, ra := splitRef(a)
	nb, rb := splitRef(b)
	if na != nb {
		return na < nb
	}

	return ra < rb
}

func splitRef(s string) (int, string) {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	n, err := strconv.Atoi(s[:i])
	if err != nil {
		return math.MaxInt, s
	}

	return n, s[i:]
}
