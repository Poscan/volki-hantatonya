import { clock, stopStatuses, wholeMeters } from '../shared/format.js';

const { onMounted, onBeforeUnmount, ref, watch } = Vue;
const planColor = '#1565c0', trackColor = '#087e69', deviationColor = '#c6253b', matchedColor = '#9343b4';
const gapMs = 15000;
const ms = (sample) => Date.parse(sample?.at);
const latLng = (point) => [point.lat, point.lon];
const during = (time, event) => Date.parse(event.from) <= time && time <= Date.parse(event.to);
const containsIndex = (event, index) => event.startIndex <= index && index <= event.endIndex;

function samplePosition(trip, index) {
	const sample = trip.telemetry[index];
	if (!sample) return;
	const time = ms(sample);
	const road = trip.roadDetours?.find((detour) => during(time, detour));
	if (!road) {
		const uncertain = trip.injected?.some((event) => event.kind === 'deviation' && during(time, event)) ||
			trip.report?.deviations.some((event) => containsIndex(event, index));
		return uncertain ? undefined : latLng(sample.position);
	}
	const point = sample.position;
	const longitudeScale = Math.cos(point.lat * Math.PI / 180);
	let nearest, bestDistance = Infinity;
	for (let i = 1; i < road.path.length; i++) {
		const a = road.path[i - 1], b = road.path[i];
		const x = (a.lon - point.lon) * longitudeScale, y = a.lat - point.lat;
		const dx = (b.lon - a.lon) * longitudeScale, dy = b.lat - a.lat;
		const lengthSquared = dx * dx + dy * dy;
		if (!lengthSquared) continue;
		const fraction = Math.max(0, Math.min(1, -(x * dx + y * dy) / lengthSquared));
		const distance = Math.hypot(x + fraction * dx, y + fraction * dy);
		if (distance < bestDistance) {
			bestDistance = distance;
			nearest = [a.lat + fraction * (b.lat - a.lat), a.lon + fraction * (b.lon - a.lon)];
		}
	}
	return nearest;
}

function tooltip(text) {
	const span = document.createElement('span');
	span.textContent = text;
	return span;
}

function tripBounds(trip) {
	const bounds = L.latLngBounds(trip.path.map(latLng));
	for (const detour of trip.roadDetours ?? []) {
		if (ms(trip.telemetry.at(-1)) >= Date.parse(detour.from)) bounds.extend(L.latLngBounds(detour.path.map(latLng)));
	}
	return bounds;
}

function drawTripGeometry(layer, trip, match) {
	const { telemetry, report } = trip;
	const deviations = report?.deviations ?? [];
	const roadDetours = trip.roadDetours ?? [];
	L.polyline(trip.path.map(latLng), { color: planColor, weight: 6 }).addTo(layer);
	for (const segment of match?.segments ?? []) {
		L.polyline(segment.geometry.map(latLng), {
			color: matchedColor, weight: 5, opacity: 0.95, interactive: false, smoothFactor: 0,
		}).addTo(layer);
	}

	const blocked = [...roadDetours, ...(trip.injected ?? []).filter((event) => event.kind === 'deviation')]
		.map(({ from, to }) => [Date.parse(from), Date.parse(to)]);
	for (const event of deviations) blocked.push([ms(telemetry[event.startIndex]), ms(telemetry[event.endIndex])]);
	const tracks = [];
	let track;
	for (let i = 0; i < telemetry.length; i++) {
		const time = ms(telemetry[i]);
		if (blocked.some(([from, to]) => from <= time && time <= to)) {
			track = undefined;
			continue;
		}
		if (!track || time - ms(telemetry[i - 1]) > gapMs) {
			track = [];
			tracks.push(track);
		}
		track.push(latLng(telemetry[i].position));
	}
	L.polyline(tracks, { color: trackColor, weight: 3, dashArray: '6 4' }).addTo(layer);
	const latest = ms(telemetry.at(-1));
	for (const detour of roadDetours) {
		const from = Date.parse(detour.from), to = Date.parse(detour.to);
		if (!(latest >= from)) continue;
		const detected = deviations.some((event) => ms(telemetry[event.startIndex]) <= to && from <= ms(telemetry[event.endIndex]));
		L.polyline(detour.path.map(latLng), {
			color: detected ? deviationColor : trackColor,
			weight: 5, smoothFactor: 0, className: 'trip-road-detour',
		}).bindTooltip(detected ? 'Дорожный объезд со сходом' : 'Дорожный объезд').addTo(layer);
	}

	for (const stop of report?.stops ?? []) {
		L.circleMarker(latLng(stop.position), { radius: 4, color: planColor, fillColor: '#fff', fillOpacity: 1 })
			.bindTooltip(tooltip(stop.name + ' · ' + stopStatuses[stop.status])).addTo(layer);
	}
	for (const event of deviations) {
		for (const [index, label] of [[event.startIndex, 'Начало схода'], [event.endIndex, 'Конец схода']]) {
			const location = samplePosition(trip, index);
			if (location) L.circleMarker(location, { radius: 5, color: deviationColor }).bindTooltip(label).addTo(layer);
		}
		for (const [reference, label] of [
			[event.plannedStart, 'Начало схода по плану'],
			[event.plannedEnd, 'Конец схода по плану'],
			[event.plannedPeak, 'Максимальное удаление · точка на плане'],
		]) {
			if (!reference) continue;
			L.circleMarker(latLng(reference.position), { radius: 6, color: '#fff', weight: 2, fillColor: planColor, fillOpacity: 1 })
				.bindTooltip(label + ' · ' + wholeMeters.format(reference.distanceM) + ' м от начала').addTo(layer);
		}
	}
}

const phaseLabels = { red: 'Красный', green: 'Зелёный', yellow: 'Жёлтый' };

export default {
	props: {
		trip: Object, trips: { type: Array, default: () => [] }, match: Object,
		simulationAt: [Number, String], focus: Object, replayAt: Number,
	},
	emits: ['select'],
	setup(props, { emit, expose }) {
		const canvas = ref(null);
		const showSignals = ref(true);
		const markerById = new Map();
		const requests = new AbortController();
		let map, overlay, buses, replay, signals, observer;
		let signalMarkers = [], phases = [], signalFetchStarted = false;

		function fit() {
			if (!map) return;
			const bounds = L.latLngBounds([]);
			for (const trip of props.trips.length ? props.trips : props.trip ? [props.trip] : []) {
				bounds.extend(tripBounds(trip));
			}
			if (bounds.isValid()) map.fitBounds(bounds, { padding: [24, 24], maxZoom: 16, animate: false });
		}
		expose({ fit });

		function drawSelection() {
			if (!overlay) return;
			overlay.clearLayers();
			if (props.trip) drawTripGeometry(overlay, props.trip, props.match);
		}

		function drawBuses() {
			if (!buses) return;
			const visible = new Set();
			for (const trip of props.trips) {
				const position = samplePosition(trip, trip.telemetry.length - 1);
				if (!position) continue;
				const finished = trip.status === 'completed';
				const unavailable = Boolean(trip.gpsUnavailable);
				const color = unavailable ? '#716458' : finished ? (trip.report?.passed ? trackColor : deviationColor) : planColor;
				const radius = trip.id === props.trip?.id ? 8 : 6;
				let marker = markerById.get(trip.id);
				if (!marker) {
					marker = L.circleMarker(position, { color: '#fff', weight: 2, fillOpacity: 1 }).addTo(buses);
					marker.on('click', () => emit('select', trip.id));
					markerById.set(trip.id, marker);
				}
				if (marker.gpsUnavailable !== unavailable) {
					const label = '№ ' + trip.routeNumber + ' · автобус ' + trip.vehicleId.slice(-3) + (unavailable ? ' · GPS недоступен' : '');
					marker.unbindTooltip().bindTooltip(tooltip(label), {
						direction: 'top', offset: [0, -5], permanent: unavailable, className: unavailable ? 'trip-gps-lost' : '',
					});
					marker.gpsUnavailable = unavailable;
				}
				marker.setLatLng(position).setRadius(radius).setStyle({ fillColor: color, dashArray: unavailable ? '3 2' : null });
				visible.add(trip.id);
			}
			for (const [id, marker] of markerById) {
				if (visible.has(id)) continue;
				buses.removeLayer(marker);
				markerById.delete(id);
			}
			markerById.get(props.trip?.id)?.bringToFront();
		}

		function drawReplay() {
			if (!replay) return;
			const samples = props.trip?.telemetry ?? [];
			const instant = props.replayAt;
			let position;
			if (Number.isFinite(instant) && samples.length) {
				let first = 0, last = samples.length;
				while (first < last) {
					const middle = Math.floor((first + last) / 2);
					if (ms(samples[middle]) <= instant) first = middle + 1;
					else last = middle;
				}
				const index = first - 1;
				if (index >= 0 && instant - ms(samples[index]) <= gapMs) position = samplePosition(props.trip, index);
			}
			if (position) replay.setLatLng(position).addTo(map);
			else replay.remove();
		}

		async function fetchSignals() {
			signalFetchStarted = true;
			try {
				const response = await fetch('/api/v1/traffic-signals', { signal: requests.signal });
				if (!response.ok) return;
				const data = await response.json();
				if (!map || !data.available || !data.phases?.length) return;
				phases = data.phases;
				const icon = L.divIcon({
					className: 'traffic-signal-marker', html: '<span class="traffic-signal-timer"></span>',
					iconSize: [10, 10], iconAnchor: [5, 5],
				});
				signalMarkers = data.signals.map((signal) => ({
					offset: signal.offset,
					marker: L.marker(latLng(signal), { icon, keyboard: false }).bindTooltip('', { direction: 'top' }).addTo(signals),
				}));
				drawSignals();
			} catch {
				// The assessment map remains usable without the optional signal layer.
			}
		}

		function drawSignals() {
			if (!map) return;
			const instant = typeof props.simulationAt === 'number' ? props.simulationAt : Date.parse(props.simulationAt);
			if (!Number.isFinite(instant) || !showSignals.value) {
				signals.remove();
				return;
			}
			if (!signalFetchStarted) void fetchSignals();
			if (!phases.length) return;
			signals.addTo(map);
			const cycle = phases.reduce((sum, phase) => sum + phase.seconds, 0);
			for (const { marker, offset } of signalMarkers) {
				let position = ((Math.floor(instant / 1000) + offset) % cycle + cycle) % cycle;
				const phase = phases.find(({ seconds }) => {
					if (position < seconds) return true;
					position -= seconds;
					return false;
				});
				const element = marker.getElement();
				if (!phase || !element) continue;
				const remaining = phase.seconds - position;
				element.dataset.phase = phase.color;
				element.querySelector('.traffic-signal-timer').textContent = remaining + ' с';
				marker.setTooltipContent('Симуляция: ' + phaseLabels[phase.color] + ' · до переключения ' + remaining + ' с');
			}
		}

		onMounted(() => {
			map = L.map(canvas.value, { zoomAnimation: false }).setView([61.254, 73.396], 13);
			L.tileLayer('https://{s}.tile.openstreetmap.org/{z}/{x}/{y}.png', {
				maxZoom: 19, attribution: '&copy; участники <a href="https://www.openstreetmap.org/copyright">OpenStreetMap</a>',
			}).addTo(map);
			overlay = L.layerGroup().addTo(map);
			buses = L.layerGroup().addTo(map);
			signals = L.layerGroup();
			replay = L.circleMarker([0, 0], { radius: 8, color: '#fff', fillColor: trackColor, fillOpacity: 1 });
			const resize = () => map?.invalidateSize({ pan: false });
			observer = new ResizeObserver(resize);
			observer.observe(canvas.value);
			const updateZoom = () => canvas.value.classList.toggle('traffic-signals-compact', map.getZoom() < 14);
			map.on('zoomend', updateZoom);
			updateZoom();
			drawSelection();
			drawBuses();
			drawReplay();
			drawSignals();
			fit();
		});

		watch([() => props.trip?.id, () => props.trips[0]?.id], fit, { flush: 'post' });
		watch(() => [props.trip, props.trip?.telemetry.length, props.trip?.report, props.match], drawSelection, { flush: 'post' });
		watch(() => [props.trips, props.trip?.id], drawBuses, { flush: 'post' });
		watch(() => [props.trip, props.replayAt], drawReplay, { flush: 'post' });
		watch(() => [props.simulationAt, showSignals.value], drawSignals, { flush: 'post' });
		watch(() => props.focus, (focus) => {
			if (map && focus) map.setView(latLng(focus), 15, { animate: false });
		});

		onBeforeUnmount(() => {
			requests.abort();
			observer?.disconnect();
			map?.remove();
			map = undefined;
		});
		return { canvas, fit, showSignals, clock };
	},
	template: `
		<section class="map-card assessment-map">
			<div class="map-card__toolbar">
				<ul class="map-key" aria-label="Обозначения на карте">
					<li><i class="map-key__plan"></i>План</li>
					<li><i class="map-key__track"></i>GPS-трек</li>
					<li><i class="map-key__detour"></i>Сход по дорогам</li>
					<li v-if="match"><i class="map-key__match"></i>По дорогам (OSRM)</li>
					<li v-if="trips.length"><i class="map-key__track map-key__point"></i>Финиш с зачётом</li>
					<li v-if="trips.length"><i class="map-key__detour map-key__point"></i>Финиш без зачёта</li>
				</ul>
				<button v-if="trip || trips.length" type="button" class="link-btn" @click="fit">Показать весь маршрут</button>
			</div>
			<div ref="canvas" class="assessment-map__canvas" aria-label="Карта проверки маршрута"></div>
			<div v-if="simulationAt" class="map-card__footer">
				<label class="toggle"><input v-model="showSignals" type="checkbox"> Светофоры · симуляция фаз</label>
				<span>{{ clock(simulationAt) }}</span>
			</div>
		</section>
	`,
};
