package roadnet

import "strings"

func publicBusRoad(tags map[string]string) (roadClass, bool, bool) {
	class, defaultAccess := classes[tags["highway"]]
	if !defaultAccess {
		switch tags["highway"] {
		case "service", "pedestrian", "track":
			// These can be driveways, pedestrian streets or farm roads.
			// Require a bus/PSV permission for the direction used.
			class = roadClass{penalty: 3, speedKM: 20}
		default:
			return class, false, false
		}
	}
	forward, backward := busDirections(tags)
	baseForward, baseBackward := directions(tags)
	return class, forward && allowsBusDirection(tags, "forward", defaultAccess, baseForward && !baseBackward),
		backward && allowsBusDirection(tags, "backward", defaultAccess, baseBackward && !baseForward)
}

// Check direction- and lane-specific access within the OSM transport
// hierarchy. A bus or PSV permission can override a general restriction.
func allowsBusDirection(tags map[string]string, direction string, defaultAccess, oneWay bool) bool {
	modes := [...]string{"bus", "psv", "motor_vehicle", "vehicle", "access"}
	decisions := [len(modes)]struct {
		lanes                          []string
		allowed, known, conditionalBan bool
	}{}
	laneCount := 1
	for i, mode := range modes {
		decision := &decisions[i]
		laneKey := mode + ":lanes"
		value := tags[laneKey+":"+direction]
		if value == "" && oneWay {
			value = tags[laneKey]
		}
		if value != "" {
			decision.lanes = strings.Split(value, "|")
			laneCount = max(laneCount, len(decision.lanes))
		}
		for _, key := range []string{mode + ":" + direction, mode} {
			if restrictiveConditional(tags[key+":conditional"]) {
				decision.conditionalBan = true
				break
			}
			value := tags[key]
			if mode == "access" && key == mode && value == "no" && tags["highway"] == "busway" {
				continue // highway=busway implies bus=designated, access=no.
			}
			if decision.allowed, decision.known = busPermission(value); decision.known {
				break
			}
		}
	}
	for lane := range laneCount {
		for i, decision := range decisions {
			if decision.conditionalBan {
				break
			}
			if lane < len(decision.lanes) {
				if allowed, known := busPermission(decision.lanes[lane]); known {
					if allowed {
						return true
					}
					break
				}
			}
			if decision.known {
				if decision.allowed {
					return true
				}
				break
			}
			if i == 1 && !defaultAccess { // No bus or PSV permission.
				break
			}
			if i == len(decisions)-1 {
				return true
			}
		}
	}
	return false
}

func busPermission(value string) (allowed, known bool) {
	switch value {
	case "yes", "designated", "official", "permissive":
		return true, true
	case "no", "private", "destination", "customers", "delivery", "agricultural", "forestry", "permit", "discouraged", "emergency", "use_sidepath":
		return false, true
	default:
		return false, false
	}
}

// The graph is static. A recognized conditional restriction excludes that
// direction conservatively instead of guessing the meaning of its schedule.
func restrictiveConditional(value string) bool {
	for _, rule := range strings.Split(value, ";") {
		mode, _, hasCondition := strings.Cut(rule, "@")
		if allowed, known := busPermission(strings.TrimSpace(mode)); hasCondition && known && !allowed {
			return true
		}
	}
	return false
}

func busDirections(tags map[string]string) (bool, bool) {
	alwaysForward, alwaysBackward := true, true
	for _, key := range []string{"oneway:bus", "oneway:psv", "oneway:motor_vehicle", "oneway:vehicle", "oneway"} {
		for _, rule := range strings.Split(tags[key+":conditional"], ";") {
			value, _, hasCondition := strings.Cut(rule, "@")
			if forward, backward, recognized := parseDirection(strings.TrimSpace(value)); hasCondition && recognized {
				alwaysForward = alwaysForward && forward
				alwaysBackward = alwaysBackward && backward
			}
		}
		if key == "oneway" {
			break
		}
		if forward, backward, recognized := parseDirection(tags[key]); recognized {
			return alwaysForward && forward, alwaysBackward && backward
		}
	}
	if oneway := tags["oneway"]; oneway == "reversible" || oneway == "alternating" {
		return false, false
	}
	for _, key := range []string{"busway", "busway:left", "busway:right"} {
		switch tags[key] {
		case "opposite", "opposite_lane", "opposite_track":
			return alwaysForward, alwaysBackward
		}
	}
	forward, backward := directions(tags)
	return alwaysForward && forward, alwaysBackward && backward
}

func parseDirection(value string) (forward, backward, recognized bool) {
	switch value {
	case "yes", "true", "1":
		return true, false, true
	case "-1", "reverse":
		return false, true, true
	case "no", "false", "0":
		return true, true, true
	case "reversible", "alternating":
		return false, false, true
	default:
		return false, false, false
	}
}
