package roadnet

import (
	"container/heap"
	"slices"

	"surgut-transit/internal/client/osm"
	"surgut-transit/pkg/geo"
)

// accessRadiusM — дорога не дальше этого от остановки считается подъездом к ней.
const accessRadiusM = 35

// OnlyHighways — копия выгрузки, в которой остались дороги классов allowed
// (тег highway) и только те остальные, без которых не подъехать к остановкам
// stops и не вернуться от них (улица с остановкой остаётся целиком). Пустой allowed — без ограничений. data не меняется.
func OnlyHighways(data *osm.Data, allowed []string, stops []geo.Point) *osm.Data {
	if len(allowed) == 0 {
		return data
	}

	keep := make(map[int64]bool, len(data.Ways))
	for _, way := range data.Ways {
		if slices.Contains(allowed, way.Tags["highway"]) {
			keep[way.ID] = true
		}
	}
	addStopAccess(data, keep, stops)

	filtered := *data
	filtered.Ways = make([]osm.Way, 0, len(keep))
	for _, way := range data.Ways {
		if keep[way.ID] {
			filtered.Ways = append(filtered.Ways, way)
		}
	}

	return &filtered
}

type link struct {
	to     int64
	way    int64
	length float64
}

// addStopAccess добавляет в keep линии кратчайших проездов от разрешённых
// дорог до запрещённых дорог у остановок и обратно.
func addStopAccess(data *osm.Data, keep map[int64]bool, stops []geo.Point) {
	forth, back := map[int64][]link{}, map[int64][]link{}
	var sources []int64
	targets := map[int64]bool{}
	boxes := make([]geo.BBox, len(stops))
	for i, stop := range stops {
		boxes[i] = geo.LineBBox([]geo.Point{stop}, accessRadiusM)
	}

	// stopWays — улицы, на которых стоят сами остановки
	stopWays := map[int64]bool{}
	point := func(id int64) geo.Point {
		n := data.Nodes[id]

		return geo.Point{Lat: n.Lat, Lon: n.Lon}
	}

	for _, way := range data.Ways {
		_, forward, backward := publicBusRoad(way.Tags)
		if _, f, b := generalRoad(way.Tags); f || b {
			forward, backward = forward || f, backward || b
		}
		if way.Tags["area"] == "yes" || (!forward && !backward) {
			continue
		}
		for k := 1; k < len(way.Nodes); k++ {
			a, b := way.Nodes[k-1], way.Nodes[k]
			pa, pb := point(a), point(b)
			length := geo.Distance(pa, pb)
			if forward {
				forth[a] = append(forth[a], link{b, way.ID, length})
				back[b] = append(back[b], link{a, way.ID, length})
			}
			if backward {
				forth[b] = append(forth[b], link{a, way.ID, length})
				back[a] = append(back[a], link{b, way.ID, length})
			}
			if keep[way.ID] {
				sources = append(sources, a, b)

				continue
			}
			segment := geo.LineBBox([]geo.Point{pa, pb}, 0)
			for i, box := range boxes {
				if segment.North < box.South || segment.South > box.North || segment.East < box.West || segment.West > box.East {
					continue
				}
				if _, offset, _ := geo.ProjectToSegment(pa, pb, stops[i]); offset <= accessRadiusM {
					targets[a], targets[b] = true, true
					stopWays[way.ID] = true
				}
			}
		}
	}

	// улица с остановкой открывается целиком, чтобы по ней можно было проехать насквозь
	streets := map[string]bool{}
	for _, way := range data.Ways {
		if stopWays[way.ID] {
			keep[way.ID] = true
			if name := way.Tags["name"]; name != "" {
				streets[name] = true
			}
		}
	}
	for _, way := range data.Ways {
		if streets[way.Tags["name"]] {
			keep[way.ID] = true
		}
	}

	// подъезд (от разрешённой дороги) и отъезд (обратно к ней)
	for _, links := range []map[int64][]link{forth, back} {
		prev := shortestFrom(links, sources)
		for node := range targets {
			for step, ok := prev[node]; ok; step, ok = prev[step.to] {
				keep[step.way] = true
			}
		}
	}
}

// shortestFrom — дерево кратчайших путей от узлов sources: для узла —
// предыдущий узел и линия, по которой в него пришли.
func shortestFrom(links map[int64][]link, sources []int64) map[int64]link {
	dist := make(map[int64]float64, len(links))
	prev := map[int64]link{}
	pq := &accessQueue{}
	for _, node := range sources {
		if _, ok := dist[node]; !ok {
			dist[node] = 0
			heap.Push(pq, accessItem{node: node})
		}
	}
	for pq.Len() > 0 {
		cur := heap.Pop(pq).(accessItem)
		if cur.dist > dist[cur.node] {
			continue
		}
		for _, l := range links[cur.node] {
			next := cur.dist + l.length
			if known, ok := dist[l.to]; ok && known <= next {
				continue
			}
			dist[l.to] = next
			prev[l.to] = link{to: cur.node, way: l.way}
			heap.Push(pq, accessItem{node: l.to, dist: next})
		}
	}

	return prev
}

type accessItem struct {
	node int64
	dist float64
}

type accessQueue []accessItem

func (q accessQueue) Len() int           { return len(q) }
func (q accessQueue) Less(i, j int) bool { return q[i].dist < q[j].dist }
func (q accessQueue) Swap(i, j int)      { q[i], q[j] = q[j], q[i] }
func (q *accessQueue) Push(x any)        { *q = append(*q, x.(accessItem)) }
func (q *accessQueue) Pop() any {
	old := *q
	it := old[len(old)-1]
	*q = old[:len(old)-1]

	return it
}
