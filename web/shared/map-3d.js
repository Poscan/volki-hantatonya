// 3D-карта на MapLibre GL: подложка из тайлов бэкенда, объёмные здания и автобусы.
import { LngLatBounds, Map as MapGL, NavigationControl, setWorkerUrl } from 'maplibre-gl';
import 'maplibre-gl/dist/maplibre-gl.css';
import workerUrl from 'maplibre-gl/dist/maplibre-gl-worker.mjs?worker&url';

setWorkerUrl(workerUrl);

export const lngLat = ({ lat, lon }) => [lon, lat];
export const collection = (features) => ({ type: 'FeatureCollection', features });
export const feature = (type, coordinates, properties = {}) => ({ type: 'Feature', properties, geometry: { type, coordinates } });

// Зум MapLibre на единицу меньше зума тайлов размером 256 px.
export function createCity3dMap(canvas) {
	const map = new MapGL({
		container: canvas,
		center: [73.396, 61.254],
		zoom: 13,
		pitch: 55,
		bearing: -15,
		minZoom: 11,
		maxZoom: 17.5,
		maxPitch: 70,
		maxBounds: [[72.9, 61.05], [73.9, 61.48]],
		attributionControl: false,
		style: {
			version: 8,
			light: { anchor: 'viewport', intensity: 0.35 },
			sources: {
				tiles: {
					type: 'raster', tiles: [location.origin + '/tiles/{z}/{x}/{y}.png'],
					tileSize: 256, minzoom: 12, maxzoom: 16, bounds: [73.14, 61.17, 73.66, 61.37],
				},
			},
			layers: [
				{ id: 'background', type: 'background', paint: { 'background-color': '#dfe3e6' } },
				{ id: 'tiles', type: 'raster', source: 'tiles' },
			],
		},
	});
	map.addControl(new NavigationControl({ visualizePitch: true }), 'top-right');
	return map;
}

export function boundsOf(points) {
	const bounds = new LngLatBounds();
	for (const point of points) bounds.extend(lngLat(point));
	return bounds;
}

const metersPerDegree = 111320;

// Прямоугольник length×width метров с центром shift метров вперёд от точки по курсу bearing.
function box([lon, lat], bearing, length, width, shift = 0) {
	const angle = bearing * Math.PI / 180;
	const forward = [Math.sin(angle), Math.cos(angle)];
	const right = [forward[1], -forward[0]];
	const corner = (along, across) => [
		lon + (forward[0] * along + right[0] * across) / (metersPerDegree * Math.cos(lat * Math.PI / 180)),
		lat + (forward[1] * along + right[1] * across) / metersPerDegree,
	];
	const front = shift + length / 2, back = shift - length / 2, side = width / 2;
	return [[corner(front, -side), corner(front, side), corner(back, side), corner(back, -side), corner(front, -side)]];
}

// Объёмы автобуса: колёса, кузов, пояс окон, крыша и лобовое стекло.
export function busModel(position, bearing, scale) {
	const part = (color, base, height, length, width, shift = 0) => feature('Polygon',
		box(position, bearing, length * scale, width * scale, shift * scale),
		{ color, base: base * scale, height: height * scale });
	return [
		part('#222831', 0, .6, 2, 2.8, 3.8),
		part('#222831', 0, .6, 2, 2.8, -3.8),
		part('#f4b400', .5, 1.7, 12, 2.6),
		part('#1d4e73', 1.7, 2.7, 11.8, 2.55),
		part('#f4b400', 2.7, 3.3, 12, 2.6),
		part('#9fd8ff', 1.2, 2.8, .4, 2.4, 6),
	];
}

export function courseBetween(from, to) {
	const east = (to.lon - from.lon) * Math.cos(from.lat * Math.PI / 180);
	return Math.atan2(east, to.lat - from.lat) * 180 / Math.PI;
}
