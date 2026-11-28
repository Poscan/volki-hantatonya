// Package roadnet — ориентированный граф улиц из выгрузки OSM и поиск
// кратчайших путей для автобусных маршрутов.
package roadnet

import (
	"container/heap"
	"errors"
	"math"
	"strconv"
	"strings"

	"surgut-transit/internal/client/osm"
	roadmodel "surgut-transit/internal/model/road"
	"surgut-transit/pkg/geo"
)

// ErrNoPath — между узлами нет пути по направлениям движения.
var ErrNoPath = errors.New("roadnet: no path")

// Edge — участок улицы между соседними узлами в направлении движения.
type Edge struct {
	To     int32
	Length float64 // м
	// Cost — длина со штрафом за класс дороги: автобус предпочитает магистрали
	Cost float64
	// SpeedMS — допустимая скорость на участке, м/с
	SpeedMS float64
	Way     int32 // индекс в Graph.WayNames
	Forward bool  // направление в порядке узлов линии OSM
}

// Graph — граф улиц. Узлы индексируются плотно с 0.
type Graph struct {
	Points     []geo.Point
	OSMIDs     []int64
	Out        [][]Edge
	WayNames   []string
	WayIDs     []int64
	WayClasses []string
	BBox       geo.BBox
	edges      int
	turns      *turnTable
}

// roadClass хранит штраф стоимости и скорость по умолчанию для класса highway.
type roadClass struct {
	penalty float64
	speedKM float64
}

var classes = map[string]roadClass{
	"motorway": {1.0, 70}, "motorway_link": {1.1, 50},
	"trunk": {1.0, 60}, "trunk_link": {1.1, 40},
	"primary": {1.0, 55}, "primary_link": {1.1, 40},
	"secondary": {1.05, 50}, "secondary_link": {1.1, 35},
	"tertiary": {1.15, 45}, "tertiary_link": {1.2, 30},
	"unclassified": {1.4, 35}, "residential": {1.7, 30},
	"living_street": {4.0, 15}, "busway": {0.9, 50},
}

// Build строит граф из выгрузки и оставляет крупнейшую сильно связную
// компоненту: из любого её узла можно доехать в любой другой с учётом
// односторонних улиц.
func Build(data *osm.Data, bbox geo.BBox) (*Graph, error) {
	return build(data, bbox, generalRoad)
}

// BuildBus builds a directed graph for public-bus itinerary planning.
func BuildBus(data *osm.Data, bbox geo.BBox) (*Graph, error) {
	g, err := build(data, bbox, publicBusRoad)
	if err != nil {
		return nil, err
	}
	g.turns = compileTurns(g, data)
	return g, nil
}

func build(data *osm.Data, bbox geo.BBox, road func(map[string]string) (roadClass, bool, bool)) (*Graph, error) {
	g := &Graph{BBox: bbox}
	index := map[int64]int32{}
	nodeIdx := func(id int64) (int32, bool) {
		if i, ok := index[id]; ok {
			return i, true
		}
		n, ok := data.Nodes[id]
		if !ok {
			return 0, false
		}
		i := int32(len(g.Points))
		index[id] = i
		g.Points = append(g.Points, geo.Point{Lat: n.Lat, Lon: n.Lon})
		g.OSMIDs = append(g.OSMIDs, id)
		g.Out = append(g.Out, nil)

		return i, true
	}

	for _, way := range data.Ways {
		if way.Tags["area"] == "yes" {
			continue
		}
		class, forward, backward := road(way.Tags)
		if !forward && !backward {
			continue
		}
		speed := class.speedKM
		if ms := parseMaxSpeed(way.Tags["maxspeed"]); ms > 0 {
			speed = ms
		}
		wayIdx := int32(len(g.WayNames))
		g.WayNames = append(g.WayNames, way.Tags["name"])
		g.WayIDs = append(g.WayIDs, way.ID)
		g.WayClasses = append(g.WayClasses, way.Tags["highway"])

		for k := 1; k < len(way.Nodes); k++ {
			a, okA := nodeIdx(way.Nodes[k-1])
			b, okB := nodeIdx(way.Nodes[k])
			if !okA || !okB || a == b {
				continue
			}
			length := geo.Distance(g.Points[a], g.Points[b])
			e := Edge{Length: length, Cost: length * class.penalty, SpeedMS: speed / 3.6, Way: wayIdx}
			if forward {
				e.To, e.Forward = b, true
				g.Out[a] = append(g.Out[a], e)
			}
			if backward {
				e.To, e.Forward = a, false
				g.Out[b] = append(g.Out[b], e)
			}
		}
	}

	if len(g.Points) == 0 {
		return nil, errors.New("roadnet: no drivable roads")
	}

	g.keepLargestSCC()
	for _, out := range g.Out {
		g.edges += len(out)
	}
	if g.edges == 0 {
		return nil, errors.New("roadnet: graph has no edges")
	}

	return g, nil
}

func generalRoad(tags map[string]string) (roadClass, bool, bool) {
	class, ok := classes[tags["highway"]]
	if !ok || !allowsBus(tags) {
		return class, false, false
	}
	forward, backward := directions(tags)
	return class, forward, backward
}

// Consult the most specific OSM access tag first.
func allowsBus(tags map[string]string) bool {
	for _, key := range []string{"bus", "psv", "motor_vehicle", "vehicle", "access"} {
		switch tags[key] {
		case "yes", "designated", "permissive", "destination":
			return true
		case "no", "private", "customers", "delivery", "agricultural", "forestry":
			return false
		}
	}
	return true
}

// directions — в какую сторону по линии можно ехать.
func directions(tags map[string]string) (forward, backward bool) {
	switch tags["oneway"] {
	case "yes", "true", "1":
		return true, false
	case "-1", "reverse":
		return false, true
	case "no", "false", "0":
		return true, true
	}
	if tags["junction"] == "roundabout" || tags["junction"] == "circular" ||
		tags["highway"] == "motorway" || tags["highway"] == "motorway_link" {
		return true, false
	}

	return true, true
}

// parseMaxSpeed — maxspeed в км/ч: "60", "60 mph", "RU:urban"; 0 — не задано.
func parseMaxSpeed(v string) float64 {
	v = strings.TrimSpace(v)
	switch v {
	case "":
		return 0
	case "RU:urban":
		return 60
	case "RU:living_street":
		return 20
	}
	mph := strings.HasSuffix(v, "mph")
	v = strings.TrimSpace(strings.TrimSuffix(v, "mph"))
	n, err := strconv.ParseFloat(v, 64)
	if err != nil || n <= 0 {
		return 0
	}
	if mph {
		n *= 1.609
	}

	return n
}

// keepLargestSCC перестраивает граф по крупнейшей сильно связной компоненте.
func (g *Graph) keepLargestSCC() {
	comp := g.scc()
	sizes := map[int32]int{}
	for _, c := range comp {
		sizes[c]++
	}
	best, bestSize := int32(-1), 0
	for c, s := range sizes {
		if s > bestSize || (s == bestSize && c < best) {
			best, bestSize = c, s
		}
	}

	remap := make([]int32, len(g.Points))
	var points []geo.Point
	var ids []int64
	for i := range g.Points {
		if comp[i] == best {
			remap[i] = int32(len(points))
			points = append(points, g.Points[i])
			ids = append(ids, g.OSMIDs[i])
		} else {
			remap[i] = -1
		}
	}

	out := make([][]Edge, len(points))
	for i, edges := range g.Out {
		from := remap[i]
		if from < 0 {
			continue
		}
		for _, e := range edges {
			if to := remap[e.To]; to >= 0 {
				e.To = to
				out[from] = append(out[from], e)
			}
		}
	}

	g.Points, g.OSMIDs, g.Out = points, ids, out
}

// scc — номер сильно связной компоненты каждого узла (Тарьян без рекурсии).
func (g *Graph) scc() []int32 {
	n := len(g.Points)
	index := make([]int32, n)
	low := make([]int32, n)
	comp := make([]int32, n)
	onStack := make([]bool, n)
	for i := range index {
		index[i] = -1
	}

	var stack []int32
	type frame struct {
		v    int32
		edge int
	}
	var counter, compCount int32

	for start := range n {
		if index[start] >= 0 {
			continue
		}
		call := []frame{{v: int32(start)}}
		index[start], low[start] = counter, counter
		counter++
		stack = append(stack, int32(start))
		onStack[start] = true

		for len(call) > 0 {
			top := &call[len(call)-1]
			v := top.v
			if top.edge < len(g.Out[v]) {
				w := g.Out[v][top.edge].To
				top.edge++
				if index[w] < 0 {
					index[w], low[w] = counter, counter
					counter++
					stack = append(stack, w)
					onStack[w] = true
					call = append(call, frame{v: w})
				} else if onStack[w] {
					low[v] = min(low[v], index[w])
				}

				continue
			}

			if low[v] == index[v] {
				for {
					w := stack[len(stack)-1]
					stack = stack[:len(stack)-1]
					onStack[w] = false
					comp[w] = compCount
					if w == v {
						break
					}
				}
				compCount++
			}
			call = call[:len(call)-1]
			if len(call) > 0 {
				parent := call[len(call)-1].v
				low[parent] = min(low[parent], low[v])
			}
		}
	}

	return comp
}

// Nodes — число узлов.
func (g *Graph) Nodes() int { return len(g.Points) }

// Edges — число направленных рёбер.
func (g *Graph) Edges() int { return g.edges }

// Nearest — ближайший к p узел графа и расстояние до него, м.
func (g *Graph) Nearest(p geo.Point) (int32, float64) {
	best, bestD := int32(-1), math.Inf(1)
	for i, q := range g.Points {
		if d := geo.Distance(p, q); d < bestD {
			best, bestD = int32(i), d
		}
	}

	return best, bestD
}

// Step — ребро пути: из узла From по Edge.
type Step struct {
	From int32
	Edge Edge
}

func (g *Graph) RoadEdge(step Step) roadmodel.RoadEdge {
	if step.Edge.Way < 0 || int(step.Edge.Way) >= len(g.WayIDs) || int(step.Edge.Way) >= len(g.WayClasses) || len(g.OSMIDs) == 0 {
		return roadmodel.RoadEdge{}
	}
	var name string
	if int(step.Edge.Way) < len(g.WayNames) {
		name = g.WayNames[step.Edge.Way]
	}
	return roadmodel.RoadEdge{
		Name:    name,
		ID:      roadmodel.EdgeID{Way: g.WayIDs[step.Edge.Way], From: g.OSMIDs[step.From], To: g.OSMIDs[step.Edge.To]},
		Highway: g.WayClasses[step.Edge.Way],
	}
}

// ShortestPath — путь минимальной стоимости из from в to (Dijkstra).
func (g *Graph) ShortestPath(from, to int32) ([]Step, error) {
	return g.shortestPath(from, to, nil, 0)
}

// ShortestPathVia finds the cheapest directed path that visits a node
// accepted by via, including either endpoint.
func (g *Graph) ShortestPathVia(from, to int32, via func(int32) bool) ([]Step, error) {
	return g.shortestPath(from, to, via, 0)
}

// FastestPath minimizes free-flow travel time on the directed road graph.
func (g *Graph) FastestPath(from, to int32, maxSpeedMS float64) ([]Step, error) {
	if g.HasTurnRestrictions() {
		parts, _, err := g.FastestItinerary([][]RoadWaypoint{{{Node: from}}, {{Node: to}}}, maxSpeedMS)
		if err != nil {
			return nil, err
		}
		steps := make([]Step, 0, len(parts[0]))
		for _, part := range parts[0] {
			steps = append(steps, part.Step)
		}
		return steps, nil
	}
	return g.shortestPath(from, to, nil, maxSpeedMS)
}

func (g *Graph) shortestPath(from, to int32, via func(int32) bool, maxSpeedMS float64) ([]Step, error) {
	n := len(g.Points)
	size := n
	source, target := int(from), int(to)
	var viaStatus []int8
	if via != nil {
		// The upper layer represents paths that have already visited a via node.
		size = 2 * n
		target += n
		viaStatus = make([]int8, n)
		if via(from) {
			source += n
		}
	}
	if source == target {
		return nil, nil
	}
	dist := make([]float64, size)
	prev := make([]int, size)
	prevEdge := make([]int, size)
	for i := range dist {
		dist[i] = math.Inf(1)
		prev[i] = -1
	}
	dist[source] = 0

	pq := &queue{{node: source}}
	for pq.Len() > 0 {
		cur := heap.Pop(pq).(item)
		if cur.dist > dist[cur.node] {
			continue
		}
		if cur.node == target {
			break
		}
		for ei, e := range g.Out[cur.node%n] {
			next := int(e.To)
			if cur.node >= n {
				next += n
			} else if via != nil {
				if viaStatus[next] == 0 {
					viaStatus[next] = -1
					if via(e.To) {
						viaStatus[next] = 1
					}
				}
				if viaStatus[next] > 0 {
					next += n
				}
			}
			cost := e.Cost
			if maxSpeedMS > 0 {
				cost = e.Length / min(e.SpeedMS, maxSpeedMS)
			}
			nd := cur.dist + cost
			if nd < dist[next] {
				dist[next] = nd
				prev[next] = cur.node
				prevEdge[next] = ei
				heap.Push(pq, item{node: next, dist: nd})
			}
		}
	}
	if prev[target] < 0 {
		return nil, ErrNoPath
	}

	var steps []Step
	for v := target; v != source; v = prev[v] {
		u := prev[v] % n
		steps = append(steps, Step{From: int32(u), Edge: g.Out[u][prevEdge[v]]})
	}
	for i, j := 0, len(steps)-1; i < j; i, j = i+1, j-1 {
		steps[i], steps[j] = steps[j], steps[i]
	}

	return steps, nil
}

type item struct {
	node int
	dist float64
}

type queue []item

func (q queue) Len() int           { return len(q) }
func (q queue) Less(i, j int) bool { return q[i].dist < q[j].dist }
func (q queue) Swap(i, j int)      { q[i], q[j] = q[j], q[i] }
func (q *queue) Push(x any)        { *q = append(*q, x.(item)) }
func (q *queue) Pop() any          { old := *q; it := old[len(old)-1]; *q = old[:len(old)-1]; return it }
