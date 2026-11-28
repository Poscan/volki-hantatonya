package route

import (
	"fmt"

	"surgut-transit/internal/algo/roadnet"
	roadmodel "surgut-transit/internal/model/road"
	"surgut-transit/pkg/geo"
)

// ring — замкнутый путь по графу с атрибутами отрезков.
type ring struct {
	points  []geo.Point
	speeds  []float64
	streets []string
	roads   []roadmodel.RoadEdge
}

// assembleRing соединяет узлы nodes по кругу кратчайшими путями.
// skipDetours: участок, который выходит намного длиннее прямой (узел привязан
// к встречной проезжей части или к соседней улице и путь делает петлю),
// пропускает такой узел и ведёт к следующему.
func assembleRing(g *roadnet.Graph, nodes []int32, skipDetours bool) (*ring, error) {
	if len(nodes) < 2 {
		return nil, fmt.Errorf("need at least 2 road nodes, got %d", len(nodes))
	}
	r := &ring{points: []geo.Point{g.Points[nodes[0]]}}

	for i := 0; i < len(nodes); {
		from := nodes[i]
		next := i + 1
		steps, err := g.ShortestPath(from, nodes[next%len(nodes)])
		if err != nil {
			return nil, fmt.Errorf("leg %d: %w", i, err)
		}
		if skipDetours {
			// пробуем пропустить до 3 узлов, если путь к ним — петля
			for skipped := 0; skipped < 3 && next+1 < len(nodes) && isDetour(g, from, nodes[next], steps); skipped++ {
				alt, err := g.ShortestPath(from, nodes[next+1])
				if err != nil {
					break
				}
				next++
				steps = alt
			}
		}
		for _, s := range steps {
			r.points = append(r.points, g.Points[s.Edge.To])
			r.speeds = append(r.speeds, s.Edge.SpeedMS)
			r.streets = append(r.streets, g.WayNames[s.Edge.Way])
			r.roads = append(r.roads, g.RoadEdge(s))
		}
		i = next
	}

	return r, nil
}

// isDetour — путь заметно длиннее прямой между концами: петля вокруг квартала
// или разворот.
func isDetour(g *roadnet.Graph, from, to int32, steps []roadnet.Step) bool {
	var length float64
	for _, s := range steps {
		length += s.Edge.Length
	}

	return length > 3*geo.Distance(g.Points[from], g.Points[to])+400
}
