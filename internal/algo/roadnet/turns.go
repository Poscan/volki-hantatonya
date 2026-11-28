package roadnet

import (
	"strings"

	"surgut-transit/internal/client/osm"
)

type turnNode struct {
	next map[Step]int
	fail int
	no   map[Step]bool
	only []map[Step]bool
}

type turnTable struct {
	nodes []turnNode
	count int
}

func (g *Graph) HasTurnRestrictions() bool { return g.TurnRestrictionCount() > 0 }

func (g *Graph) TurnRestrictionCount() int {
	if g.turns == nil {
		return 0
	}
	return g.turns.count
}

func compileTurns(g *Graph, data *osm.Data) *turnTable {
	if len(data.TurnRestrictions) == 0 {
		return nil
	}
	byWay := make(map[int64]map[int32][]Step)
	for from, edges := range g.Out {
		for _, edge := range edges {
			way := g.WayIDs[edge.Way]
			if byWay[way] == nil {
				byWay[way] = make(map[int32][]Step)
			}
			from := int32(from)
			byWay[way][from] = append(byWay[way][from], Step{From: from, Edge: edge})
		}
	}
	byNode := make(map[int64]int32, len(g.OSMIDs))
	for node, id := range g.OSMIDs {
		byNode[id] = int32(node)
	}
	// Even an unusable via way can determine the known entry point of an
	// only-turn relation. Refuse unrelated exits on that approach.
	viaStarts := make(map[int64][2]int64)
	for _, restriction := range data.TurnRestrictions {
		if len(restriction.ViaWays) > 0 {
			viaStarts[restriction.ViaWays[0]] = [2]int64{}
		}
	}
	for _, way := range data.Ways {
		if _, wanted := viaStarts[way.ID]; wanted && len(way.Nodes) > 0 {
			viaStarts[way.ID] = [2]int64{way.Nodes[0], way.Nodes[len(way.Nodes)-1]}
		}
	}
	table := &turnTable{nodes: []turnNode{{}}}
	for _, restriction := range data.TurnRestrictions {
		applied := false
		for _, kind := range busRestrictionKinds(restriction.Tags) {
			only := strings.HasPrefix(kind, "only_")
			allowed := make(map[int]map[Step]bool)
			markApproach := func(step Step) {
				if only {
					applied = true
					state := table.insert(0, step)
					if allowed[state] == nil {
						allowed[state] = make(map[Step]bool)
					}
				}
			}
			var entryPoints [2]int64
			if len(restriction.ViaWays) > 0 {
				entryPoints = viaStarts[restriction.ViaWays[0]]
			}
			restrictionSteps(restriction, kind, byWay, byNode, entryPoints, markApproach, func(steps []Step) {
				applied = true
				state := 0
				for i, step := range steps[:len(steps)-1] {
					state = table.insert(state, step)
					next := steps[i+1]
					if only {
						if allowed[state] == nil {
							allowed[state] = make(map[Step]bool)
						}
						allowed[state][next] = true
					} else if i == len(steps)-2 {
						if table.nodes[state].no == nil {
							table.nodes[state].no = make(map[Step]bool)
						}
						table.nodes[state].no[next] = true
					}
				}
			})
			for state, exits := range allowed {
				table.nodes[state].only = append(table.nodes[state].only, exits)
			}
		}
		if applied {
			table.count++
		}
	}
	table.setFailureLinks()
	return table
}

func busRestrictionKinds(tags map[string]string) []string {
	isBusMode := func(value string) bool {
		switch strings.TrimSpace(value) {
		case "bus", "psv", "motor_vehicle", "vehicle":
			return true
		default:
			return false
		}
	}
	for _, mode := range strings.FieldsFunc(tags["except"], func(r rune) bool { return r == ';' || r == ',' }) {
		if isBusMode(mode) {
			return nil
		}
	}
	if _, mode, specific := strings.Cut(tags["type"], ":"); specific && !isBusMode(mode) {
		return nil
	}
	for _, key := range []string{"restriction:bus", "restriction:psv", "restriction:motor_vehicle", "restriction:vehicle", "restriction"} {
		base, conditional := tags[key], tags[key+":conditional"]
		if base == "" && conditional == "" {
			continue
		}
		var kinds []string
		add := func(kind string) {
			if strings.HasPrefix(kind, "no_") || strings.HasPrefix(kind, "only_") {
				kinds = append(kinds, kind)
			}
		}
		add(base)
		// Apply recognized conditional restrictions conservatively until the
		// planner can evaluate OSM opening-hours expressions per intersection.
		for _, rule := range strings.Split(conditional, ";") {
			if kind, _, found := strings.Cut(rule, "@"); found {
				add(strings.TrimSpace(kind))
			}
		}
		return kinds
	}
	return nil
}

func restrictionSteps(restriction osm.TurnRestriction, kind string, byWay map[int64]map[int32][]Step, byNode map[int64]int32, entryPoints [2]int64, markApproach func(Step), emit func([]Step)) {
	viaNode, found := byNode[restriction.ViaNode]
	if len(restriction.ViaWays) == 0 && !found {
		return
	}
	var path []Step
	finish := func(fromWay int64, current int32) {
		for _, toWay := range restriction.To {
			for _, out := range byWay[toWay][current] {
				if len(path) == 1 && fromWay == toWay {
					reversal := out.Edge.To == path[0].From
					if (strings.HasSuffix(kind, "_u_turn") && !reversal) ||
						(strings.HasSuffix(kind, "_straight_on") && reversal) {
						continue
					}
				}
				emit(append(path, out))
			}
		}
	}
	var nextVia func(int64, int, int32)
	nextVia = func(fromWay int64, index int, entry int32) {
		if index == len(restriction.ViaWays) {
			finish(fromWay, entry)
			return
		}
		outgoing := byWay[restriction.ViaWays[index]]
		if len(outgoing[entry]) == 0 {
			return
		}
		visited := map[int32]bool{entry: true}
		var alongWay func(int32)
		alongWay = func(node int32) {
			for _, step := range outgoing[node] {
				next := step.Edge.To
				if visited[next] {
					continue
				}
				visited[next] = true
				path = append(path, step)
				nextVia(fromWay, index+1, next)
				alongWay(next)
				path = path[:len(path)-1]
				delete(visited, next)
			}
		}
		alongWay(entry)
	}
	for _, fromWay := range restriction.From {
		for _, outgoing := range byWay[fromWay] {
			for _, step := range outgoing {
				path = append(path[:0], step)
				if len(restriction.ViaWays) > 0 {
					firstVia := byWay[restriction.ViaWays[0]][step.Edge.To]
					if len(firstVia) > 0 {
						markApproach(step)
						nextVia(fromWay, 0, step.Edge.To)
					} else {
						for _, id := range entryPoints {
							if entry, found := byNode[id]; found && entry == step.Edge.To {
								markApproach(step)
								break
							}
						}
					}
				} else if step.Edge.To == viaNode {
					markApproach(step)
					finish(fromWay, viaNode)
				}
			}
		}
	}
}

func (table *turnTable) insert(state int, step Step) int {
	node := &table.nodes[state]
	if child, found := node.next[step]; found {
		return child
	}
	if node.next == nil {
		node.next = make(map[Step]int)
	}
	child := len(table.nodes)
	node.next[step] = child
	table.nodes = append(table.nodes, turnNode{})
	return child
}

func (table *turnTable) setFailureLinks() {
	var pending []int
	for _, state := range table.nodes[0].next {
		pending = append(pending, state)
	}
	for i := 0; i < len(pending); i++ {
		parent := pending[i]
		for step, child := range table.nodes[parent].next {
			table.nodes[child].fail = table.follow(table.nodes[parent].fail, step)
			pending = append(pending, child)
		}
	}
}

func (table *turnTable) follow(state int, step Step) int {
	for {
		if next, found := table.nodes[state].next[step]; found {
			return next
		}
		if state == 0 {
			return 0
		}
		state = table.nodes[state].fail
	}
}

func (table *turnTable) advance(state int, step Step) (int, bool) {
	if table == nil {
		return 0, true
	}
	for current := state; current != 0; current = table.nodes[current].fail {
		node := table.nodes[current]
		if node.no[step] {
			return 0, false
		}
		for _, allowed := range node.only {
			if !allowed[step] {
				return 0, false
			}
		}
	}
	return table.follow(state, step), true
}
