const { computed, onBeforeUnmount, onMounted, reactive, ref, shallowRef, watch } = Vue;

const API = '/api/v1';
const STOPS_MIN_ZOOM = 14;
const gpsUnavailableLabel = 'GPS недоступен';
const trafficSignalLabels = { red: 'Красный', green: 'Зелёный', yellow: 'Жёлтый' };

function useLiveMap() {
	const mapContainer = ref(null);
	const routes = shallowRef([]);
	const network = shallowRef(null);
	const routeVisibility = reactive({});
	const activeRoute = ref(null);
	const showStops = ref(true);
	const showSignals = ref(true);
	const signalStatus = ref('');
	const query = ref('');
	const connection = reactive({ state: 'connecting', label: 'Подключение к симуляции…' });
	const stats = reactive({ buses: '—', moving: '—', speed: null, unavailable: 0 });
	const state = { routes: new Map(), buses: new Map(), tickMs: 1000 };
	const lifetime = new AbortController();
	const trafficSignalMarkers = [];
	let map, routeLayer, stopLayer, busLayer, trafficSignalLayer, animationFrame;
	let trafficSignalPhases = [], trafficSignalCycle = 0, simulationSecond = null;

	const filteredRoutes = computed(() => {
		const term = query.value.trim().toLocaleLowerCase('ru');
		if (!term) return routes.value;
		return routes.value.filter(({ number, name }) =>
			String(number).toLocaleLowerCase('ru').includes(term) || name?.toLocaleLowerCase('ru').includes(term));
	});

	watch(showStops, () => {
		if (map) updateStopsVisibility();
	});
	watch(showSignals, (visible) => {
		if (!map) return;
		if (visible) {
			trafficSignalLayer.addTo(map);
			updateTrafficSignals();
		} else {
			trafficSignalLayer.remove();
		}
	});

	onMounted(() => {
		map = L.map(mapContainer.value, { zoomControl: false, zoomAnimation: false }).setView([61.254, 73.396], 13);
		L.control.zoom({ position: 'topright' }).addTo(map);
		L.tileLayer('https://{s}.tile.openstreetmap.org/{z}/{x}/{y}.png', {
			maxZoom: 19,
			attribution: '&copy; участники <a href="https://www.openstreetmap.org/copyright">OpenStreetMap</a>',
		}).addTo(map);
		routeLayer = L.layerGroup().addTo(map);
		stopLayer = L.layerGroup().addTo(map);
		busLayer = L.layerGroup().addTo(map);
		trafficSignalLayer = L.layerGroup().addTo(map);

		map.on('zoomend', () => {
			updateStopsVisibility();
			updateTrafficSignalSize();
		});
		updateTrafficSignalSize();
		animationFrame = requestAnimationFrame(animate);
		loadTrafficSignals();
		connect();
	});

	onBeforeUnmount(() => {
		lifetime.abort();
		cancelAnimationFrame(animationFrame);
		map?.remove();
	});

	function setStatus(state, label) {
		Object.assign(connection, { state, label });
	}

	function resetRouteFocus() {
		setActiveRoute(null);
		fitRoutes([...state.routes.values()].filter((route) => route.visible));
	}

	function updateTrafficSignalSize() {
		map.getContainer().classList.toggle('traffic-signals-compact', map.getZoom() < 14);
	}

	function trafficSignalPhase(offset) {
		const second = simulationSecond;
		if (second === null || !trafficSignalCycle) return null;
		let elapsed = ((second + offset) % trafficSignalCycle + trafficSignalCycle) % trafficSignalCycle;
		for (const phase of trafficSignalPhases) {
			if (elapsed < phase.seconds) return { ...phase, remaining: phase.seconds - elapsed };
			elapsed -= phase.seconds;
		}
	}

	function updateTrafficSignals() {
		if (!map.hasLayer(trafficSignalLayer)) return;
		for (const { marker, offset } of trafficSignalMarkers) {
			const icon = marker.getElement();
			if (!icon) continue;
			const phase = trafficSignalPhase(offset);
			if (!phase) continue;
			icon.dataset.phase = phase.color;
			icon.querySelector('.traffic-signal-timer').textContent = phase.remaining + ' с';
			if (marker.isTooltipOpen()) marker.getTooltip().update();
		}
	}

	function trafficSignalTooltip(phase) {
		return phase ? 'Симуляция: ' + trafficSignalLabels[phase.color] + ' · до переключения ' + phase.remaining + ' с' :
			'Симуляция фаз';
	}

	async function loadTrafficSignals() {
		try {
			const data = await fetchJSON(API + '/traffic-signals');
			if (lifetime.signal.aborted) return;
			if (!data.available) {
				signalStatus.value = '· нет данных';
				return;
			}
			trafficSignalPhases = data.phases;
			trafficSignalCycle = trafficSignalPhases.reduce((total, phase) => total + phase.seconds, 0);
			const icon = L.divIcon({
				className: 'traffic-signal-marker',
				html: '<span class="traffic-signal-timer"></span>',
				iconSize: [10, 10], iconAnchor: [5, 5],
			});
			for (const signal of data.signals) {
				const { offset } = signal;
				const marker = L.marker([signal.lat, signal.lon], { icon, keyboard: false })
					.bindTooltip(() => trafficSignalTooltip(trafficSignalPhase(offset)), { direction: 'top' })
					.addTo(trafficSignalLayer);
				trafficSignalMarkers.push({ marker, offset });
			}
			signalStatus.value = '· ' + data.signals.length;
			updateTrafficSignals();
		} catch (err) {
			if (lifetime.signal.aborted) return;
			signalStatus.value = '· недоступны';
		}
	}

	function escapeHTML(s) {
		return String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[c]);
	}


	async function loadRoutes() {
		const [routeData, networkData] = await Promise.all([
			fetchJSON(API + '/routes'), fetchJSON(API + '/network'),
		]);
		if (lifetime.signal.aborted) return;
		const availableRoutes = routeData.routes ?? [];
		for (const route of availableRoutes) {
			const latlngs = (route.path || []).map((p) => [p.lat, p.lng]);
			const line = L.polyline(latlngs, { color: route.color, weight: 4, opacity: 0.75 });
			line.on('click', () => setActiveRoute(route.id));
			line.bindTooltip(`№ ${escapeHTML(route.number)} · ${escapeHTML(route.name)}`, { sticky: true });
			routeLayer.addLayer(line);

			const stops = L.layerGroup();
			for (const s of route.stops || []) {
				L.circleMarker([s.position.lat, s.position.lng], {
					radius: 4,
					color: route.color,
					weight: 2,
					fillColor: '#fff',
					fillOpacity: 1,
				})
					.bindTooltip(`${escapeHTML(s.name)}<br><small>маршрут № ${escapeHTML(route.number)}</small>`)
					.addTo(stops);
			}

			state.routes.set(route.id, { route, line, stops, visible: true });
			routeVisibility[route.id] = true;
		}

		routes.value = availableRoutes;
		network.value = networkData;
		fitRoutes([...state.routes.values()]);
		updateStopsVisibility();
	}

	function fitRoutes(entries) {
		const bounds = L.latLngBounds([]);
		for (const r of entries) bounds.extend(r.line.getBounds());
		if (bounds.isValid()) map.fitBounds(bounds, { padding: [28, 28] });
	}

	function setRouteVisible(id, visible) {
		const r = state.routes.get(id);
		if (!r) return;
		r.visible = visible;
		routeVisibility[id] = visible;
		if (visible) routeLayer.addLayer(r.line);
		else routeLayer.removeLayer(r.line);
		if (!visible && activeRoute.value === id) setActiveRoute(null);
		updateStopsVisibility();
		for (const bus of state.buses.values()) applyBusVisibility(bus);
	}

	function setActiveRoute(id) {
		activeRoute.value = id;
		for (const [rid, r] of state.routes) {
			const active = rid === id;
			r.line.setStyle({ weight: active ? 7 : 4, opacity: id && !active ? 0.25 : 0.75 });
			if (active) r.line.bringToFront();
		}
		if (id) {
			const r = state.routes.get(id);
			if (!r.visible) setRouteVisible(id, true);
			fitRoutes([r]);
		}
		updateStopsVisibility();
		for (const bus of state.buses.values()) applyBusVisibility(bus);
	}

	function updateStopsVisibility() {
		const zoomOK = map.getZoom() >= STOPS_MIN_ZOOM;
		for (const [id, r] of state.routes) {
			const show = showStops.value && r.visible && (zoomOK || activeRoute.value === id) && (!activeRoute.value || activeRoute.value === id);
			if (show && !stopLayer.hasLayer(r.stops)) stopLayer.addLayer(r.stops);
			if (!show && stopLayer.hasLayer(r.stops)) stopLayer.removeLayer(r.stops);
		}
	}

	function busIcon(color, number) {
		return L.divIcon({
			className: '',
			iconSize: [30, 30],
			iconAnchor: [15, 15],
			popupAnchor: [0, -14],
			html: `<div class="bus" style="--bus-color:${escapeHTML(color)}"><div class="bus__arrow"></div><div class="bus__body">${escapeHTML(number)}</div></div>`,
		});
	}

	function popupHTML(v) {
		const route = state.routes.get(v.route_id);
		const status = v.gps_unavailable ? gpsUnavailableLabel + ' · последняя известная позиция' :
			v.status === 'at_stop' ? 'стоит на остановке' :
			v.status === 'at_signal' ? 'ожидает зелёного сигнала' : 'в пути';
		return `<div class="live-map__popup">
			<b>№ ${escapeHTML(v.route_number)}</b> · ${escapeHTML(v.plate)}
			<table>
				<tr><td>Маршрут</td><td>${escapeHTML(route ? route.route.name : v.route_id)}</td></tr>
				<tr><td>Статус</td><td>${status}</td></tr>
				<tr><td>Скорость</td><td>${v.gps_unavailable ? '—' : Math.round(v.speed_kmh || 0) + ' км/ч'}</td></tr>
				<tr><td>${v.status === 'at_stop' ? 'Остановка' : 'Следующая'}</td><td>${escapeHTML(v.next_stop_name || '—')}</td></tr>
				<tr><td>Круг</td><td>${(v.laps || 0) + 1}, пройдено ${Math.round((v.progress || 0) * 100)}%</td></tr>
			</table>
		</div>`;
	}

	function applyBusVisibility(bus) {
		const r = state.routes.get(bus.data.route_id);
		const visible = !r || r.visible;
		if (visible && !busLayer.hasLayer(bus.marker)) busLayer.addLayer(bus.marker);
		if (!visible && busLayer.hasLayer(bus.marker)) busLayer.removeLayer(bus.marker);
		const root = bus.marker.getElement() && bus.marker.getElement().querySelector('.bus');
		if (root) {
			root.classList.toggle('is-dimmed', !!activeRoute.value && activeRoute.value !== bus.data.route_id);
			root.classList.toggle('is-stopped', !bus.data.gps_unavailable && bus.data.status === 'at_stop');
			root.classList.toggle('is-gps-unavailable', Boolean(bus.data.gps_unavailable));
		}
	}

	function applySnapshot(snap) {
		if (snap.tick_ms) state.tickMs = snap.tick_ms;
		const second = Math.floor(Date.parse(snap.simulation_at) / 1000);
		if (Number.isFinite(second) && second !== simulationSecond) {
			simulationSecond = second;
			updateTrafficSignals();
		}
		const now = performance.now();
		const seen = new Set();

		for (const v of snap.vehicles || []) {
			seen.add(v.id);
			const to = L.latLng(v.position.lat, v.position.lng);
			const bearing = v.bearing || 0;
			let bus = state.buses.get(v.id);

			if (!bus) {
				const route = state.routes.get(v.route_id);
				const color = route ? route.route.color : '#455a64';
				const marker = L.marker(to, { icon: busIcon(color, v.route_number || '?'), keyboard: false, riseOnHover: true });
				marker.bindPopup('');
				marker.on('popupopen', () => marker.setPopupContent(popupHTML(bus.data)));
				bus = { marker, from: to, to, fromBearing: bearing, toBearing: bearing, t0: now, dur: 1, data: v };
				state.buses.set(v.id, bus);
				busLayer.addLayer(marker);
			} else {
				// Do not interpolate across a gap in received positions.
				const gap = v.gps_unavailable || bus.data.gps_unavailable;
				if (gap) bus.marker.setLatLng(to);
				bus.from = gap ? to : bus.marker.getLatLng();
				bus.fromBearing = gap ? bearing : (bus.current ?? bus.toBearing);
				bus.to = to;
				bus.toBearing = bearing;
				bus.t0 = now;
				bus.dur = state.tickMs;
				bus.data = v;
				if (bus.marker.isPopupOpen()) bus.marker.setPopupContent(popupHTML(v));
			}

			const unavailable = Boolean(v.gps_unavailable);
			if (unavailable && !bus.gpsUnavailable) {
				bus.marker.bindTooltip(gpsUnavailableLabel, {
					permanent: true, direction: 'top', offset: [0, -13], className: 'trip-gps-lost',
				});
			} else if (!unavailable && bus.gpsUnavailable) {
				bus.marker.unbindTooltip();
			}
			bus.gpsUnavailable = unavailable;
			applyBusVisibility(bus);
		}

		for (const [id, bus] of state.buses) {
			if (!seen.has(id)) {
				busLayer.removeLayer(bus.marker);
				state.buses.delete(id);
			}
		}

		updateStats(snap.vehicles || []);
	}

	function updateStats(vehicles) {
		const moving = vehicles.filter((v) => !v.gps_unavailable && v.status === 'moving');
		const unavailable = vehicles.filter((v) => v.gps_unavailable).length;
		const avg = moving.length ? moving.reduce((s, v) => s + (v.speed_kmh || 0), 0) / moving.length : 0;
		Object.assign(stats, { buses: vehicles.length, moving: moving.length, speed: Math.round(avg), unavailable });
	}

	// кратчайший поворот между азимутами
	function lerpAngle(a, b, t) {
		const d = ((((b - a) % 360) + 540) % 360) - 180;
		return a + d * t;
	}

	function animate(now) {
		for (const bus of state.buses.values()) {
			const t = Math.min(1, (now - bus.t0) / bus.dur);
			const lat = bus.from.lat + (bus.to.lat - bus.from.lat) * t;
			const lng = bus.from.lng + (bus.to.lng - bus.from.lng) * t;
			bus.marker.setLatLng([lat, lng]);

			bus.current = lerpAngle(bus.fromBearing, bus.toBearing, t);
			const arrow = bus.marker.getElement() && bus.marker.getElement().querySelector('.bus__arrow');
			if (arrow) arrow.style.transform = `rotate(${bus.current}deg)`;
		}
		animationFrame = requestAnimationFrame(animate);
	}


	function wait(ms) {
		const signal = lifetime.signal;
		return new Promise((resolve) => {
			if (signal.aborted) {
				resolve();
				return;
			}
			const timer = setTimeout(done, ms);
			signal.addEventListener('abort', done, { once: true });
			function done() {
				clearTimeout(timer);
				signal.removeEventListener('abort', done);
				resolve();
			}
		});
	}

	function fetchStream(url) {
		return fetch(url, { headers: { Accept: 'application/json' }, signal: lifetime.signal });
	}

	async function fetchJSON(url) {
		const response = await fetchStream(url);
		if (!response.ok) throw new Error(`${url}: HTTP ${response.status}`);
		return response.json();
	}

	async function stream(onLive) {
		const response = await fetchStream(API + '/vehicles/stream');
		if (!response.ok || !response.body) throw new Error('HTTP ' + response.status);
		const reader = response.body.pipeThrough(new TextDecoderStream()).getReader();
		let buffered = '';
		let firstSnapshot = true;
		try {
			while (!lifetime.signal.aborted) {
				const { value, done } = await reader.read();
				if (done || lifetime.signal.aborted) break;
				buffered += value;
				const lines = buffered.split('\n');
				buffered = lines.pop();
				for (const line of lines) {
					if (!line.trim()) continue;
					const message = JSON.parse(line);
					if (message.error) throw new Error(message.error.message || 'Ошибка потока');
					if (!message.result) continue;
					applySnapshot(message.result);
					if (firstSnapshot) {
						firstSnapshot = false;
						setStatus('live', 'Данные поступают в реальном времени');
						onLive();
					}
				}
			}
		} finally {
			await reader.cancel().catch(() => {});
			reader.releaseLock();
		}
		throw new Error('Поток закрыт');
	}

	async function connect() {
		while (!lifetime.signal.aborted) {
			try {
				await loadRoutes();
				break;
			} catch {
				if (lifetime.signal.aborted) return;
				setStatus('error', 'Не удалось загрузить маршруты. Повтор через 3 с');
				await wait(3000);
			}
		}

		let delay = 1000;
		while (!lifetime.signal.aborted) {
			try {
				await stream(() => { delay = 1000; });
			} catch {
				if (lifetime.signal.aborted) return;
				setStatus('error', 'Нет связи с сервером. Переподключение…');
				try {
					const snapshot = await fetchJSON(API + '/vehicles');
					if (!lifetime.signal.aborted) applySnapshot(snapshot);
				} catch {
					// Оставляем последний снимок, пока сервер недоступен.
				}
				await wait(delay);
				delay = Math.min(delay * 2, 15000);
			}
		}
	}

	return {
		mapContainer, routes, network, routeVisibility, activeRoute, showStops, showSignals,
		signalStatus, query, connection, stats, filteredRoutes, setActiveRoute, setRouteVisible, resetRouteFocus,
	};
}

export default {
	name: 'LiveMap',
	setup: useLiveMap,
	template: `
		<section class="live-map" aria-labelledby="live-map-title">
			<header class="page-heading live-map__heading">
				<h1 id="live-map-title">Карта движения</h1>
				<p class="status" :class="{ 'is-live': connection.state === 'live', 'is-error': connection.state === 'error' }" role="status">
					<span class="status__dot"></span>{{ connection.label }}
				</p>
			</header>
			<div class="workspace live-map__workspace">
				<div class="map-card live-map__canvas" ref="mapContainer" role="region" aria-label="Карта Сургута с автобусами"></div>
				<aside class="workspace-sidebar live-map__sidebar" aria-label="Управление картой">
					<dl class="stats">
						<div><dt>Автобусов</dt><dd>{{ stats.buses }}</dd></div>
						<div><dt>В движении</dt><dd>{{ stats.moving }}</dd></div>
						<div><dt>Ср. скорость</dt><dd>{{ stats.speed === null ? '—' : stats.speed + ' км/ч' }}</dd></div>
						<div v-if="stats.unavailable" class="stats__wide"><dt>GPS недоступен</dt><dd>{{ stats.unavailable }}</dd></div>
					</dl>

					<section class="live-map__layers" aria-labelledby="live-map-layers">
						<h2 id="live-map-layers">Слои карты</h2>
						<label class="toggle"><input type="checkbox" v-model="showStops">Остановки</label>
						<label class="toggle">
							<input type="checkbox" v-model="showSignals">
							<span>Светофоры <span class="toggle__status">{{ signalStatus }}</span></span>
						</label>
						<p v-if="showSignals" class="traffic-signal-hint">Фазы симулируются. Приблизьте карту или наведите на светофор, чтобы увидеть таймер.</p>
					</section>

					<section class="live-map__routes" aria-labelledby="live-map-routes">
						<div class="live-map__route-heading">
							<h2 id="live-map-routes">Маршруты <span v-if="routes.length">{{ routes.length }}</span></h2>
							<button type="button" class="link-btn" :disabled="!routes.length" @click="resetRouteFocus">Общий вид</button>
						</div>
						<label class="live-map__search">
							<span>Поиск маршрута</span>
							<input type="search" v-model="query" placeholder="Номер или название" :disabled="!routes.length">
						</label>
						<p v-if="routes.length && !filteredRoutes.length" class="live-map__empty">Маршруты не найдены</p>
						<ul class="routes">
							<li v-for="route in filteredRoutes" :key="route.id" class="route" :class="{ 'is-active': activeRoute === route.id, 'is-hidden': !routeVisibility[route.id] }">
								<button type="button" class="live-map__route-focus" :aria-pressed="activeRoute === route.id" @click="setActiveRoute(activeRoute === route.id ? null : route.id)">
									<span class="route__badge" :style="{ backgroundColor: route.color }">{{ route.number }}</span>
									<span class="route__text">
										<span class="route__name" :title="route.name">{{ route.name }}</span>
										<span class="route__meta">{{ (route.length_m / 1000).toFixed(1) }} км · {{ route.stops?.length ?? 0 }} ост. · {{ route.vehicles ?? 0 }} авт.</span>
									</span>
								</button>
								<input type="checkbox" :checked="routeVisibility[route.id]" :aria-label="'Показывать маршрут ' + route.number" @change="setRouteVisible(route.id, $event.target.checked)">
							</li>
						</ul>
					</section>

					<footer v-if="network" class="panel__footer">
						Дорожная сеть OSM · {{ network.nodes ?? 0 }} узлов · {{ network.edges ?? 0 }} рёбер
						<div v-if="network.osm_timestamp">Данные OSM на {{ network.osm_timestamp }}</div>
						<div v-if="network.source">Источник: {{ network.source }}</div>
						<div v-if="routes.some((route) => route.id.startsWith('portal-'))">Дополнительные маршруты · <a href="https://bus.admsurgut.ru/">Транспортный портал Сургута</a></div>
					</footer>
				</aside>
			</div>
		</section>
	`,
};
