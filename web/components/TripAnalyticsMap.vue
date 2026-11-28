<script setup>
import L from 'leaflet';
import { onBeforeUnmount, onMounted, ref, watch } from 'vue';
import { createCityMap, observeMapSize } from '../shared/leaflet-map.js';
import { clock, stopStatuses, wholeMeters } from '../shared/format.js';

const props = defineProps({ trip: { type: Object, required: true } });
const canvas = ref(null);
const colors = {
	plan: '#2f6fdf', track: '#1d9a6c', gap: '#8a94a6', deviation: '#e5484d',
	on_time: '#1d9a6c', early: '#f2a33a', late: '#f2a33a', missed: '#e5484d', pending: '#8a94a6',
};
const legend = [
	{ label: 'плановый маршрут', color: colors.plan, mark: 'line' },
	{ label: 'GPS-трек', color: colors.track, mark: 'line' },
	{ label: 'пропажа GPS', color: colors.gap, mark: 'dashed' },
	{ label: 'сход с маршрута', color: colors.deviation, mark: 'line' },
	{ label: 'остановка вовремя', color: colors.on_time, mark: 'dot' },
	{ label: 'раньше / позже допуска', color: colors.late, mark: 'dot' },
	{ label: 'пропуск остановки', color: colors.missed, mark: 'dot' },
];
const fitPadding = [24, 24];
let map, layers, disconnect;
const coordinates = ({ lat, lon }) => [lat, lon];

function tooltip(text) {
	const element = document.createElement('span');
	element.textContent = text;
	return element;
}

function trackParts(telemetry) {
	const parts = [];
	const gaps = [];
	let current = [];
	for (const [index, point] of telemetry.entries()) {
		if (point.gapBefore && index > 0) {
			gaps.push([telemetry[index - 1].position, point.position]);
			if (current.length) parts.push(current);
			current = [];
		}
		current.push(point.position);
	}
	if (current.length) parts.push(current);
	return { parts, gaps };
}

function drawPlan() {
	L.polyline(props.trip.plannedPath.map(coordinates), { color: colors.plan, weight: 6, opacity: .55 })
		.bindTooltip(tooltip('Плановый маршрут ' + props.trip.routeNumber), { sticky: true })
		.addTo(layers);
}

function drawTrack() {
	const { parts, gaps } = trackParts(props.trip.telemetry ?? []);
	for (const part of parts) {
		L.polyline(part.map(coordinates), { color: colors.track, weight: 3, opacity: .9 }).addTo(layers);
	}
	for (const gap of gaps) {
		L.polyline(gap.map(coordinates), { color: colors.gap, weight: 3, dashArray: '6 8' })
			.bindTooltip(tooltip('Пропажа GPS'), { sticky: true }).addTo(layers);
	}
}

function deviationEdge(position, text) {
	L.circleMarker(coordinates(position), {
		radius: 6, weight: 3, color: colors.deviation, fillColor: '#fff', fillOpacity: 1,
	}).bindTooltip(tooltip(text), { direction: 'top' }).addTo(layers);
}

function drawDeviations() {
	const telemetry = props.trip.telemetry ?? [];
	for (const event of props.trip.report.deviations ?? []) {
		const points = telemetry.slice(Math.max(0, event.startIndex - 1), event.endIndex + 2).map(({ position }) => position);
		if (!points.length) continue;
		const summary = 'Сход ' + clock(event.startedAt) + ' - ' + clock(event.endedAt) + ', до ' +
			wholeMeters.format(event.maxDistanceM) + ' м';
		L.polyline(points.map(coordinates), { color: colors.deviation, weight: 6, opacity: .95 })
			.bindTooltip(tooltip(summary), { sticky: true }).addTo(layers);
		deviationEdge(telemetry[event.startIndex].position, 'Начало схода ' + clock(event.startedAt));
		deviationEdge(telemetry[event.endIndex].position, 'Конец схода ' + clock(event.endedAt));
	}
}

function drawStops() {
	for (const stop of props.trip.report.stops ?? []) {
		const status = stopStatuses[stop.status] ?? stop.status;
		L.circleMarker(coordinates(stop.position), {
			radius: 5, weight: 1.5, color: '#fff', fillColor: colors[stop.status] ?? colors.pending, fillOpacity: .95,
		}).bindTooltip(tooltip(stop.name + ' · ' + status + ' · план ' + clock(stop.planned)), { direction: 'top' })
			.addTo(layers);
	}
}

function draw() {
	if (!map) return;
	layers.clearLayers();
	drawPlan();
	drawTrack();
	drawDeviations();
	drawStops();
	const path = props.trip.plannedPath ?? [];
	if (path.length) map.fitBounds(L.latLngBounds(path.map(coordinates)), { padding: fitPadding, animate: false });
}

onMounted(() => {
	map = createCityMap(canvas.value);
	layers = L.layerGroup().addTo(map);
	disconnect = observeMapSize(map);
	draw();
});

watch(() => props.trip, draw);

onBeforeUnmount(() => {
	disconnect?.();
	map?.remove();
	map = null;
});
</script>

<template>
	<div class="analytics-map-wrap">
		<div ref="canvas" class="analytics-map" role="img"
			:aria-label="'Карта рейса: плановый маршрут ' + trip.routeNumber + ', GPS-трек, сходы и остановки'" />
		<ul class="analytics-map-legend">
			<li v-for="item in legend" :key="item.label">
				<span :class="'analytics-map-legend__' + item.mark" :style="{ '--legend': item.color }" />{{ item.label }}
			</li>
		</ul>
	</div>
</template>
