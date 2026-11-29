<script setup>
import { Marker, Popup } from 'maplibre-gl';
import { onBeforeUnmount, onMounted, ref, watch } from 'vue';
import { boundsOf, busModel, collection, courseBetween, createCity3dMap, feature, lngLat } from '../shared/map-3d.js';
import { loadBuildings } from '../shared/buildings.js';
import { trafficColor, trafficLevel } from '../shared/road-traffic.js';
import { activeClosures, pathBetween } from '../shared/simulation-detour.js';
import { timelinePoint } from '../shared/simulation-timeline.js';
import {
	phaseCycle, showTrafficSignalPhase, trafficSignalElement, trafficSignalPhase, trafficSignalTooltip,
	updateTrafficSignalSize,
} from '../shared/traffic-signal.js';

const props = defineProps({
	stops: { type: Array, required: true },
	selected: { type: Array, required: true },
	plan: Object,
	basePlan: Object,
	placingClosure: Boolean,
	elapsed: { type: Number, required: true },
	departureAt: String,
	intervalSeconds: { type: Number, default: 0 },
	trafficLayer: Object,
	trafficClock: Object,
	fitOptions: { type: Function, required: true },
});
const emit = defineEmits(['add', 'close-road', 'reopen-road']);
const canvas = ref(null);
const follow = ref(false);
let map, ready = false, resizeObserver, hoverPopup, trafficLines = [];
let waypointMarkers = [], closureMarkers = [], busLabels = [], busPositions = [];
const signalRequest = new AbortController();
const buildingsFailed = ref(false);
const signalMarkers = [];
let phases = [], cycle = 0, lastSignalSecond;

const setData = (id, features) => { if (ready) map.getSource(id)?.setData(collection(features)); };
const line = (path, properties) => feature('LineString', path.map(lngLat), properties);

function addLayers() {
	const empty = { type: 'geojson', data: collection([]) };
	for (const id of ['traffic', 'route', 'stops', 'buildings', 'buses']) map.addSource(id, empty);
	const round = { 'line-cap': 'round', 'line-join': 'round' };
	map.addLayer({ id: 'traffic', type: 'line', source: 'traffic', layout: round,
		paint: { 'line-width': 7, 'line-color': ['get', 'color'], 'line-opacity': .8 } });
	for (const [kind, color, width, dash] of [
		['base', '#6b7280', 3, [1.5, 2]], ['casing', '#ffffff', 8], ['outbound', '#147aee', 5],
		['return', '#9b3cce', 5, [1.8, 1.4]], ['detour', '#f08c00', 6],
	]) {
		map.addLayer({ id: 'route-' + kind, type: 'line', source: 'route', filter: ['==', ['get', 'kind'], kind],
			layout: dash ? { 'line-join': 'round' } : round,
			paint: { 'line-color': color, 'line-width': width, ...(dash ? { 'line-dasharray': dash } : {}) } });
	}
	map.addLayer({ id: 'stops', type: 'circle', source: 'stops',
		paint: { 'circle-radius': 5, 'circle-color': '#25768a', 'circle-stroke-color': '#fff', 'circle-stroke-width': 1.5 } });
	map.addLayer({ id: 'buildings', type: 'fill-extrusion', source: 'buildings', minzoom: 11,
		paint: { 'fill-extrusion-color': '#c9bfb2', 'fill-extrusion-height': ['get', 'height'], 'fill-extrusion-opacity': .75 } });
	map.addLayer({ id: 'buses', type: 'fill-extrusion', source: 'buses',
		paint: { 'fill-extrusion-color': ['get', 'color'], 'fill-extrusion-base': ['get', 'base'], 'fill-extrusion-height': ['get', 'height'] } });
}

function drawStops() {
	setData('stops', props.stops.map((stop) => feature('Point', lngLat(stop.position), { id: stop.id, name: stop.name })));
}

function clickMap({ point, lngLat: at }) {
	const [hit] = map.queryRenderedFeatures(point, { layers: ['stops'] });
	const stop = hit && props.stops.find(({ id }) => id === hit.properties.id);
	if (props.placingClosure) emit('close-road', stop?.position ?? { lat: at.lat, lon: at.lng });
	else if (stop) emit('add', stop);
}

function marker(element, position, options = {}) {
	return new Marker({ element, ...options }).setLngLat(lngLat(position)).addTo(map);
}

function badge(className, text) {
	const element = document.createElement('div');
	element.className = className;
	element.textContent = text;
	return element;
}

function drawClosures() {
	if (!map) return;
	for (const item of closureMarkers) item.remove();
	closureMarkers = activeClosures(props.plan).map((closure) => {
		const element = badge('simulation-map__closure simulation-map__pin', '⛔');
		element.title = 'Авария · ' + (closure.roadName || 'дорога без названия') + ' · нажмите, чтобы снять';
		element.addEventListener('click', (event) => {
			event.stopPropagation();
			emit('reopen-road', closure.index);
		});
		return marker(element, closure.roadPosition);
	});
}

function drawSelection() {
	if (!map) return;
	for (const item of waypointMarkers) item.remove();
	const grouped = new Map();
	for (const [index, { id, position }] of props.selected.entries()) {
		const entry = grouped.get(id) ?? { position, labels: [] };
		entry.labels.push(index + 1);
		grouped.set(id, entry);
	}
	waypointMarkers = [...grouped.values()].map(({ position, labels }) =>
		marker(badge('simulation-map__waypoint simulation-map__pin', labels.join('·')), position, { anchor: 'bottom' }));
}

function fleetPlans() {
	return props.plan ? [props.plan, ...(props.plan.followers ?? [])] : [];
}

// Крупнее настоящего на дальних масштабах, чтобы автобус оставался виден.
const busScale = () => Math.min(8, Math.max(2.2, 2 ** (16.8 - map.getZoom())));

function drawBusModels() {
	if (!map) return;
	const scale = busScale();
	setData('buses', busPositions.flatMap((bus) => bus ? busModel(lngLat(bus.point), bus.course, scale) : []));
}

function moveBuses() {
	if (!map) return;
	busPositions = fleetPlans().map((busPlan, index) => {
		const seconds = props.elapsed - index * props.intervalSeconds;
		const label = busLabels[index];
		if (label) label.getElement().style.visibility = seconds < 0 ? 'hidden' : 'visible';
		if (seconds < 0) return null;
		const point = timelinePoint(busPlan.path, seconds);
		// курс: от текущей точки к следующей отличающейся, у конца пути — прежний
		const next = busPlan.path.find((p) => p.seconds > seconds && (p.lat !== point.lat || p.lon !== point.lon));
		label?.setLngLat(lngLat(point));
		return { point, course: next ? courseBetween(point, next) : busPositions[index]?.course ?? 0 };
	});
	drawBusModels();
	const lead = busPositions[0];
	if (follow.value && lead) map.jumpTo({ center: lngLat(lead.point), bearing: lead.course });
}

function drawBuses() {
	for (const label of busLabels) label.remove();
	busPositions = [];
	const plans = fleetPlans();
	busLabels = plans.map((busPlan, index) => marker(
		badge('simulation-map__bus-label', plans.length > 1 ? '🚌 ' + (index + 1) : '🚌'), busPlan.path[0],
		{ anchor: 'bottom', offset: [0, -28] }));
}

function toggleFollow() {
	follow.value = !follow.value;
	if (follow.value && busPositions[0]) {
		map.jumpTo({ center: lngLat(busPositions[0].point), zoom: 16.5, pitch: 65, bearing: busPositions[0].course, padding: padding() });
	}
}

async function loadSignals() {
	try {
		const response = await fetch('/api/v1/traffic-signals', { signal: signalRequest.signal });
		if (!response.ok) return;
		const data = await response.json();
		if (!map || !data.available || !data.phases?.length) return;
		phases = data.phases;
		cycle = phaseCycle(phases);
		for (const signal of data.signals) {
			const element = trafficSignalElement();
			const item = marker(element, signal, { anchor: 'bottom' });
			signalMarkers.push({ marker: item, offset: signal.offset });
		}
		updateSignals(true);
	} catch {
		// The route uses the server's signal timing even if the overlay fails.
	}
}

async function showBuildings() {
	buildingsFailed.value = false;
	try {
		const data = await loadBuildings();
		map?.getSource('buildings')?.setData(data);
	} catch {
		// Без зданий карта остаётся рабочей.
		buildingsFailed.value = true;
	}
}

function updateSignals(force = false) {
	if (!map || !cycle) return;
	const second = Math.floor(Date.parse(props.plan?.departureAt ?? props.departureAt) / 1000 + props.elapsed);
	if (!Number.isFinite(second) || (!force && second === lastSignalSecond)) return;
	lastSignalSecond = second;
	const bounds = map.getBounds();
	const near = map.getZoom() >= 12.5;
	for (const { marker: item, offset } of signalMarkers) {
		const shown = near && bounds.contains(item.getLngLat());
		item.getElement().style.display = shown ? '' : 'none';
		if (!shown) continue;
		const phase = trafficSignalPhase(phases, cycle, second, offset);
		showTrafficSignalPhase(item, phase);
		item.getElement().title = trafficSignalTooltip(phase);
	}
}

function padding() {
	const { clientWidth: x, clientHeight: y } = map.getContainer();
	const { paddingTopLeft: [left, top], paddingBottomRight: [right, bottom] } = props.fitOptions({ x, y });
	// MapLibre не вписывает границы, если панель занимает почти весь холст
	const share = (a, b, size) => Math.min(1, size * 0.7 / (a + b || 1));
	const kx = share(left, right, x), ky = share(top, bottom, y);
	return { top: top * ky, left: left * kx, bottom: bottom * ky, right: right * kx };
}

function fit() {
	if (!map || !props.plan) return;
	follow.value = false;
	// отступы прошлых перемещений MapLibre складывает с новыми
	map.setPadding({ top: 0, left: 0, bottom: 0, right: 0 });
	const bounds = boundsOf([...props.plan.path, ...props.plan.stops.map(({ position }) => position)]);
	map.fitBounds(bounds, { padding: padding(), maxZoom: 15, pitch: 50, bearing: 0, animate: false });
}

function drawRoute() {
	if (!map) return;
	const features = [];
	if (props.plan) {
		const { path } = props.plan;
		const turnaround = props.plan.turnaround?.pathIndex;
		if (props.basePlan && props.basePlan !== props.plan) features.push(line(props.basePlan.path, { kind: 'base' }));
		features.push(line(path, { kind: 'casing' }));
		features.push(line(turnaround === undefined ? path : path.slice(0, turnaround + 1), { kind: 'outbound' }));
		if (turnaround !== undefined) features.push(line(path.slice(turnaround), { kind: 'return' }));
		for (const busPlan of fleetPlans()) {
			for (const { fromSeconds, toSeconds } of busPlan.detours ?? []) {
				features.push(line(pathBetween(busPlan.path, fromSeconds, toSeconds), { kind: 'detour' }));
			}
		}
	}
	setData('route', features);
	drawBuses();
	moveBuses();
	if (props.plan && props.plan === props.basePlan) fit();
}

function locate(stop) {
	if (!map) return;
	follow.value = false;
	map.jumpTo({ center: lngLat(stop.position), zoom: Math.max(map.getZoom(), 15), padding: padding() });
}

defineExpose({ fit, locate });

function drawTraffic() {
	const data = props.trafficLayer;
	trafficLines = [];
	if (data) {
		const segments = new Map();
		for (const edge of data.edges) {
			const lines = segments.get(edge.profile_id) ?? [];
			lines.push(edge.points.map(lngLat));
			segments.set(edge.profile_id, lines);
		}
		trafficLines = data.profiles.map((profile) => ({ profile, coordinates: segments.get(profile.profile_id) ?? [] }));
	}
	updateTraffic();
}

function updateTraffic() {
	const clock = props.trafficClock;
	setData('traffic', clock ? trafficLines.map(({ profile, coordinates }) => feature('MultiLineString', coordinates,
		{ color: trafficColor(trafficLevel(profile, clock, props.trafficLayer.influence).factor) })) : []);
}

function viewChanged() {
	updateTrafficSignalSize(canvas.value, map.getZoom() + 1);
	updateSignals(true);
}

onMounted(() => {
	map = createCity3dMap(canvas.value.firstElementChild);
	hoverPopup = new Popup({ closeButton: false, closeOnClick: false, offset: 8 });
	// не 'load': тот ждёт все тайлы подложки, и при медленной сети слои не появлялись
	map.once('style.load', () => {
		addLayers();
		ready = true;
		drawStops();
		drawTraffic();
		drawRoute();
		void showBuildings();
		map.on('click', clickMap);
		map.on('mousemove', 'stops', ({ features: [stop], lngLat: at }) => {
			map.getCanvas().style.cursor = 'pointer';
			hoverPopup.setLngLat(at).setText(stop.properties.name).addTo(map);
		});
		map.on('mouseleave', 'stops', () => {
			map.getCanvas().style.cursor = '';
			hoverPopup.remove();
		});
	});
	map.on('zoom', drawBusModels);
	map.on('moveend', viewChanged);
	// ручное перетаскивание карты отключает слежение
	map.on('dragstart', () => { follow.value = false; });
	resizeObserver = new ResizeObserver(() => map?.resize());
	resizeObserver.observe(canvas.value);
	drawSelection();
	drawClosures();
	viewChanged();
	void loadSignals();
});
onBeforeUnmount(() => {
	signalRequest.abort();
	resizeObserver?.disconnect();
	map?.remove();
	map = null;
	ready = false;
});
watch(() => props.stops, drawStops);
watch(() => props.selected, drawSelection);
watch(() => props.placingClosure, (placing) => canvas.value?.classList.toggle('is-placing-closure', placing));
watch(() => props.trafficLayer, drawTraffic);
watch(() => props.trafficClock, updateTraffic);
watch([() => props.plan, () => props.elapsed, () => props.departureAt, () => props.intervalSeconds], ([plan], [previousPlan]) => {
	if (plan !== previousPlan) {
		drawRoute();
		drawClosures();
	} else {
		moveBuses();
	}
	updateSignals();
}, { flush: 'post' });
</script>

<template>
	<div ref="canvas" class="map-workspace__canvas" role="region" aria-label="3D-карта автобусных остановок и маршрута">
		<div class="simulation-map__gl"></div>
		<button v-if="plan" type="button" class="simulation-map__follow" :aria-pressed="follow"
			:aria-label="follow ? 'Свободная камера' : 'Следить за автобусом'"
			:title="follow ? 'Свободная камера' : 'Следить за автобусом'" @click="toggleFollow">🎥</button>
		<button v-if="buildingsFailed" type="button" class="simulation-map__retry" @click="showBuildings">
			Здания не загрузились · повторить
		</button>
	</div>
</template>
