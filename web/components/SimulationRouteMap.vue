<script setup>
import L from 'leaflet';
import { onBeforeUnmount, onMounted, ref, watch } from 'vue';
import { createCityMap, observeMapSize } from '../shared/leaflet-map.js';
import { createRoadTrafficOverlay } from '../shared/road-traffic.js';
import { activeClosures, pathBetween } from '../shared/simulation-detour.js';
import { timelinePoint } from '../shared/simulation-timeline.js';
import {
	phaseCycle, showTrafficSignalPhase, trafficSignalIcon, trafficSignalPhase, trafficSignalTooltip,
	trafficSignalTooltipOptions, updateTrafficSignalSize,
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
let map, stopLayer, routeLayer, selectionLayer, closureLayer, disconnect, trafficOverlay;
let buses = [];
const signalRequest = new AbortController();
const signalMarkers = [];
let phases = [], cycle = 0, lastSignalSecond;
const coordinates = ({ lat, lon }) => [lat, lon];

function tooltip(text) {
	const element = document.createElement('span');
	element.textContent = text;
	return element;
}

function drawStops() {
	if (!map) return;
	stopLayer.clearLayers();
	for (const stop of props.stops) {
		L.circleMarker(coordinates(stop.position), {
			radius: 5, weight: 1.5, color: '#fff', fillColor: '#25768a', fillOpacity: .9,
			className: 'simulation-map__stop', bubblingMouseEvents: false,
		}).bindTooltip(tooltip(stop.name), { direction: 'top' })
			.on('click', () => clickStop(stop)).addTo(stopLayer);
	}
}

function clickStop(stop) {
	if (props.placingClosure) emit('close-road', stop.position);
	else emit('add', stop);
}

function clickMap({ latlng }) {
	if (props.placingClosure) emit('close-road', { lat: latlng.lat, lon: latlng.lng });
}

function drawClosures() {
	if (!map) return;
	closureLayer.clearLayers();
	for (const closure of activeClosures(props.plan)) {
		const label = document.createElement('span');
		label.textContent = '⛔';
		L.marker(coordinates(closure.roadPosition), {
			icon: L.divIcon({ className: 'simulation-map__closure', html: label, iconSize: [26, 26], iconAnchor: [13, 13] }),
			keyboard: false, zIndexOffset: 900,
		}).bindTooltip(tooltip('Авария · ' + (closure.roadName || 'дорога без названия') + ' · нажмите, чтобы снять'), { direction: 'top' })
			.on('click', () => emit('reopen-road', closure.index)).addTo(closureLayer);
	}
}

function drawSelection() {
	if (!map) return;
	selectionLayer.clearLayers();
	const grouped = new Map();
	for (const [index, stop] of props.selected.entries()) {
		const labels = grouped.get(stop.id) ?? [];
		labels.push(index + 1);
		grouped.set(stop.id, labels);
	}
	for (const { id, position } of props.selected) {
		const labels = grouped.get(id);
		if (!labels) continue;
		grouped.delete(id);
		const text = document.createElement('span');
		text.textContent = labels.join('·');
		L.marker(coordinates(position), {
			icon: L.divIcon({ className: 'simulation-map__waypoint', html: text, iconSize: [26, 26], iconAnchor: [13, 25] }),
			interactive: false, keyboard: false,
		}).addTo(selectionLayer);
	}
}

function fleetPlans() {
	return props.plan ? [props.plan, ...(props.plan.followers ?? [])] : [];
}

function moveBuses() {
	const plans = fleetPlans();
	buses.forEach((bus, index) => {
		const seconds = props.elapsed - index * props.intervalSeconds;
		bus.setOpacity(seconds < 0 ? 0 : 1);
		bus.setLatLng(coordinates(timelinePoint(plans[index].path, Math.max(0, seconds))));
	});
}

function busIcon(number, count) {
	const label = document.createElement('span');
	label.textContent = '🚌';
	if (count > 1) {
		const badge = document.createElement('small');
		badge.textContent = number;
		label.append(badge);
	}
	return L.divIcon({ className: 'simulation-map__bus', html: label, iconSize: [30, 30], iconAnchor: [15, 15] });
}

function drawBuses() {
	const plans = fleetPlans();
	buses = plans.map((busPlan, index) => L.marker(coordinates(busPlan.path[0]), {
		icon: busIcon(index + 1, plans.length), interactive: false, keyboard: false, zIndexOffset: 1000 - index,
	}).addTo(map));
}

async function loadSignals() {
	try {
		const response = await fetch('/api/v1/traffic-signals', { signal: signalRequest.signal });
		if (!response.ok) return;
		const data = await response.json();
		if (!map || !data.available || !data.phases?.length) return;
		phases = data.phases;
		cycle = phaseCycle(phases);
		const pane = map.createPane('simulationSignals');
		pane.style.zIndex = '570';
		const icon = trafficSignalIcon();
		for (const signal of data.signals) {
			const marker = L.marker(coordinates(signal), { pane: 'simulationSignals', icon, keyboard: false })
				.bindTooltip('', trafficSignalTooltipOptions).addTo(map);
			signalMarkers.push({ marker, offset: signal.offset });
		}
		updateSignals(true);
	} catch {
		// The route uses the server's signal timing even if the overlay fails.
	}
}

function updateSignals(force = false) {
	if (!map || !cycle) return;
	const second = Math.floor(Date.parse(props.plan?.departureAt ?? props.departureAt) / 1000 + props.elapsed);
	if (!Number.isFinite(second) || (!force && second === lastSignalSecond)) return;
	lastSignalSecond = second;
	const bounds = map.getBounds();
	for (const { marker, offset } of signalMarkers) {
		if (!bounds.contains(marker.getLatLng())) continue;
		const phase = trafficSignalPhase(phases, cycle, second, offset);
		showTrafficSignalPhase(marker, phase);
		marker.setTooltipContent(trafficSignalTooltip(phase));
	}
}

function fit() {
	if (!map || !props.plan) return;
	const bounds = L.latLngBounds(props.plan.path.map(coordinates));
	bounds.extend(L.latLngBounds(props.plan.stops.map(({ position }) => coordinates(position))));
	map.fitBounds(bounds, { ...props.fitOptions(map.getSize()), maxZoom: 16, animate: false });
}

function drawRoute() {
	if (!map) return;
	routeLayer.clearLayers();
	for (const bus of buses) bus.remove();
	buses = [];
	if (!props.plan) return;
	const path = props.plan.path.map(coordinates);
	const turnaround = props.plan.turnaround?.pathIndex;
	const outbound = turnaround === undefined ? path : path.slice(0, turnaround + 1);
	const style = { smoothFactor: 0, interactive: false };
	if (props.basePlan && props.basePlan !== props.plan) {
		L.polyline(props.basePlan.path.map(coordinates), {
			...style, color: '#6b7280', weight: 3, opacity: .7, dashArray: '4 6', className: 'simulation-map__base',
		}).addTo(routeLayer);
	}
	L.polyline(path, { ...style, color: '#fff', weight: 8, opacity: .82 }).addTo(routeLayer);
	L.polyline(outbound, { ...style, color: '#147aee', weight: 5, className: 'simulation-map__route' }).addTo(routeLayer);
	if (turnaround !== undefined) {
		L.polyline(path.slice(turnaround), {
			...style, color: '#9b3cce', weight: 5, dashArray: '9 7',
			className: 'simulation-map__return',
		}).addTo(routeLayer);
	}
	for (const busPlan of fleetPlans()) {
		for (const { fromSeconds, toSeconds } of busPlan.detours ?? []) {
			L.polyline(pathBetween(busPlan.path, fromSeconds, toSeconds).map(coordinates), {
				...style, color: '#f08c00', weight: 6, className: 'simulation-map__detour',
			}).addTo(routeLayer);
		}
	}
	drawBuses();
	moveBuses();
	if (props.plan === props.basePlan) fit();
}

function locate(stop) {
	if (!map) return;
	map.setView(coordinates(stop.position), Math.max(map.getZoom(), 15), { animate: false });
	const { paddingTopLeft, paddingBottomRight } = props.fitOptions(map.getSize());
	map.panBy(L.point(paddingBottomRight).subtract(L.point(paddingTopLeft)).divideBy(2), { animate: false });
}

defineExpose({ fit, locate });

function drawTraffic() {
	trafficOverlay?.remove();
	trafficOverlay = null;
	if (map && props.trafficLayer) {
		trafficOverlay = createRoadTrafficOverlay(map, props.trafficLayer);
		updateTraffic();
	}
}

function updateTraffic() {
	if (props.trafficClock) trafficOverlay?.update(props.trafficClock);
}

onMounted(() => {
	map = createCityMap(canvas.value);
	routeLayer = L.layerGroup().addTo(map);
	stopLayer = L.layerGroup().addTo(map);
	selectionLayer = L.layerGroup().addTo(map);
	closureLayer = L.layerGroup().addTo(map);
	map.on('click', clickMap);
	disconnect = observeMapSize(map);
	drawStops();
	drawSelection();
	drawRoute();
	drawClosures();
	map.on('zoomend moveend', () => {
		if (canvas.value) updateTrafficSignalSize(canvas.value, map.getZoom());
		updateSignals(true);
	});
	updateTrafficSignalSize(canvas.value, map.getZoom());
	void loadSignals();
	drawTraffic();
});
onBeforeUnmount(() => {
	signalRequest.abort();
	disconnect?.();
	map?.remove();
	map = null;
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
	<div ref="canvas" class="map-workspace__canvas" role="region" aria-label="Карта автобусных остановок и маршрута" />
</template>
