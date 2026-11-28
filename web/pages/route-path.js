import L from 'leaflet';

const degreesInCircle = 360;

export function measuredPath(latlngs) {
	const points = new Array(latlngs.length);
	const distances = new Array(latlngs.length);
	for (let i = 0; i < latlngs.length; i++) {
		points[i] = L.latLng(latlngs[i]);
		distances[i] = i ? distances[i - 1] + points[i - 1].distanceTo(points[i]) : 0;
	}
	return { points, distances, length: distances.length ? distances[distances.length - 1] : 0 };
}

export function pointOnPath(path, distance) {
	const along = wrapDistance(distance, path.length);
	const i = segmentIndex(path.distances, along);
	const start = path.points[i];
	const end = path.points[i + 1];
	const segmentLength = path.distances[i + 1] - path.distances[i];
	const part = segmentLength > 0 ? (along - path.distances[i]) / segmentLength : 0;
	return {
		latlng: L.latLng(start.lat + (end.lat - start.lat) * part, start.lng + (end.lng - start.lng) * part),
		bearing: segmentBearing(start, end),
	};
}

function wrapDistance(distance, length) {
	return ((distance % length) + length) % length;
}

function segmentIndex(distances, distance) {
	let low = 0;
	let high = distances.length - 1;
	while (low < high - 1) {
		const middle = (low + high) >> 1;
		if (distances[middle] <= distance) low = middle;
		else high = middle;
	}
	return low;
}

function segmentBearing(start, end) {
	const east = (end.lng - start.lng) * Math.cos(start.lat * Math.PI / 180);
	const north = end.lat - start.lat;
	const degrees = Math.atan2(east, north) * 180 / Math.PI;
	return (degrees + degreesInCircle) % degreesInCircle;
}
