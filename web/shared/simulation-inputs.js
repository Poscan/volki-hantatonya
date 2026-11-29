export function adjacentDuplicateIndex(stops) {
	return stops.findIndex((stop, index) => stop.id === stops[index + 1]?.id);
}

export function isWholeNumberInRange(value, min, max) {
	return Number.isInteger(value) && value >= min && value <= max;
}
