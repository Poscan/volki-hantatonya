// Карта автобусов Сургута: маршруты и остановки из /api/v1/routes,
// положения автобусов — из потока /api/v1/vehicles/stream (NDJSON
// gRPC-Gateway). Между снимками маркеры плавно анимируются.
(function () {
	'use strict';

	const API = '/api/v1';
	const STOPS_MIN_ZOOM = 14;
	const gpsUnavailableLabel = 'GPS недоступен';
	const trafficSignalLabels = { red: 'Красный', green: 'Зелёный', yellow: 'Жёлтый' };
	let trafficSignalPhases = [];
	let trafficSignalCycle = 0;
	let simulationSecond = null;
	let fleetSecond = null;

	const state = {
		routes: new Map(), // id -> {route, line, stops: L.LayerGroup, visible, item}
		buses: new Map(), // id -> {marker, el, from, to, fromBearing, toBearing, t0, dur, data}
		activeRoute: null,
		showStops: true,
		tickMs: 1000,
	};

	const map = L.map('map', { zoomControl: false, preferCanvas: false }).setView([61.254, 73.396], 13);
	L.control.zoom({ position: 'topright' }).addTo(map);
	L.tileLayer('https://{s}.tile.openstreetmap.org/{z}/{x}/{y}.png', {
		maxZoom: 19,
		attribution: '&copy; участники <a href="https://www.openstreetmap.org/copyright">OpenStreetMap</a>',
	}).addTo(map);

	const routeLayer = L.layerGroup().addTo(map);
	const stopLayer = L.layerGroup().addTo(map);
	const busLayer = L.layerGroup().addTo(map);
	const trafficSignalLayer = L.layerGroup().addTo(map);
	const trafficSignalMarkers = [];
	const tripDemo = attachTripDemo(map, [routeLayer, stopLayer, busLayer], (at) => {
		fleetSecond = at ? Math.floor(Date.parse(at) / 1000) : null;
		updateTrafficSignals();
	}, () => selectTab(el('tab-fleet'), true));

	// ---------- UI ----------
	const el = (id) => document.getElementById(id);
	const statusBox = el('status');
	const panel = el('panel');
	const panelToggle = el('panel-toggle');
	const tabList = el('panel-tabs');
	const tabs = Array.from(tabList.querySelectorAll('[role="tab"]'));

	function selectTab(selected, focus = false) {
		if (selected.getAttribute('aria-selected') !== 'true') {
			for (const tab of tabs) {
				const active = tab === selected;
				tab.setAttribute('aria-selected', String(active));
				tab.tabIndex = active ? 0 : -1;
				el(tab.getAttribute('aria-controls')).hidden = !active;
			}
			el('panel-body').scrollTop = 0;
			tripDemo.syncPanel();
		}
		if (focus) selected.focus();
	}

	tabList.addEventListener('click', (event) => {
		const tab = event.target.closest('[role="tab"]');
		if (tab) selectTab(tab, true);
	});

	tabList.addEventListener('keydown', (event) => {
		const index = tabs.indexOf(event.target);
		if (index === -1) return;
		const next = {
			ArrowLeft: (index + tabs.length - 1) % tabs.length,
			ArrowRight: (index + 1) % tabs.length,
			Home: 0,
			End: tabs.length - 1,
		}[event.key];
		if (next === undefined) return;
		event.preventDefault();
		selectTab(tabs[next], true);
	});

	function setStatus(kind, text) {
		statusBox.classList.toggle('is-live', kind === 'live');
		statusBox.classList.toggle('is-error', kind === 'error');
		statusBox.querySelector('.status__text').textContent = text;
	}

	panelToggle.addEventListener('click', () => {
		const collapsed = panel.classList.toggle('is-collapsed');
		panelToggle.setAttribute('aria-expanded', String(!collapsed));
		panelToggle.setAttribute('aria-label', collapsed ? 'Развернуть панель' : 'Свернуть панель');
	});

	el('fit-all').addEventListener('click', () => {
		setActiveRoute(null);
		fitRoutes([...state.routes.values()].filter((r) => r.visible));
	});

	el('toggle-stops').addEventListener('change', (e) => {
		state.showStops = e.target.checked;
		updateStopsVisibility();
	});

	el('toggle-traffic-signals').addEventListener('change', (e) => {
		if (e.target.checked) {
			trafficSignalLayer.addTo(map);
			updateTrafficSignals();
		} else {
			trafficSignalLayer.remove();
		}
	});

	map.on('zoomend', () => {
		updateStopsVisibility();
		updateTrafficSignalSize();
	});
	updateTrafficSignalSize();

	function updateTrafficSignalSize() {
		map.getContainer().classList.toggle('traffic-signals-compact', map.getZoom() < 14);
	}

	function trafficSignalPhase(offset) {
		const second = fleetSecond ?? simulationSecond;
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
		const status = el('traffic-signal-status');
		try {
			const data = await fetchJSON(API + '/traffic-signals');
			if (!data.available) {
				status.textContent = '· нет данных';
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
			status.textContent = '· ' + data.signals.length;
			updateTrafficSignals();
		} catch (err) {
			console.warn('traffic signals:', err);
			status.textContent = '· недоступны';
		}
	}

	function escapeHTML(s) {
		return String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[c]);
	}

	// ---------- Маршруты ----------
	async function loadRoutes() {
		const [routesResp, network] = await Promise.all([
			fetchJSON(API + '/routes'),
			fetchJSON(API + '/network'),
		]);

		const list = el('routes');
		list.innerHTML = '';

		for (const route of routesResp.routes || []) {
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

			const item = document.createElement('li');
			item.className = 'route';
			item.innerHTML = `
				<span class="route__badge" style="background:${escapeHTML(route.color)}">${escapeHTML(route.number)}</span>
				<span class="route__text">
					<div class="route__name" title="${escapeHTML(route.name)}">${escapeHTML(route.name)}</div>
					<div class="route__meta">${(route.length_m / 1000).toFixed(1)} км · ${(route.stops || []).length} ост. · ${route.vehicles || 0} авт.</div>
				</span>
				<input type="checkbox" checked aria-label="Показывать маршрут ${escapeHTML(route.number)}">`;
			const checkbox = item.querySelector('input');
			checkbox.addEventListener('click', (e) => e.stopPropagation());
			checkbox.addEventListener('change', () => setRouteVisible(route.id, checkbox.checked));
			item.addEventListener('click', () => setActiveRoute(state.activeRoute === route.id ? null : route.id));
			list.appendChild(item);

			state.routes.set(route.id, { route, line, stops, visible: true, item });
		}

		const n = network || {};
		el('network').innerHTML =
			`Дорожная сеть OSM: ${n.nodes || 0} узлов, ${n.edges || 0} рёбер` +
			(n.osm_timestamp ? `<br>Данные OSM на ${escapeHTML(n.osm_timestamp)}` : '') +
			(n.source ? `<br>Источник: ${escapeHTML(n.source)}` : '') +
			([...state.routes.keys()].some((id) => id.startsWith('portal-'))
				? '<br>Дополнительные маршруты: <a href="https://bus.admsurgut.ru/">Транспортный портал Сургута</a>'
				: '');

		tripDemo.setRoutes(routesResp.routes || []);
		fitRoutes([...state.routes.values()]);
		updateStopsVisibility();
	}

	function fitRoutes(entries) {
		const bounds = L.latLngBounds([]);
		for (const r of entries) bounds.extend(r.line.getBounds());
		if (bounds.isValid()) map.fitBounds(bounds, { paddingTopLeft: [window.innerWidth > 640 ? 350 : 20, 20], paddingBottomRight: [20, 20] });
	}

	function setRouteVisible(id, visible) {
		const r = state.routes.get(id);
		if (!r) return;
		r.visible = visible;
		r.item.classList.toggle('is-hidden', !visible);
		if (visible) routeLayer.addLayer(r.line);
		else routeLayer.removeLayer(r.line);
		if (!visible && state.activeRoute === id) setActiveRoute(null);
		updateStopsVisibility();
		for (const bus of state.buses.values()) applyBusVisibility(bus);
	}

	function setActiveRoute(id) {
		state.activeRoute = id;
		for (const [rid, r] of state.routes) {
			const active = rid === id;
			r.item.classList.toggle('is-active', active);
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
			const show = state.showStops && r.visible && (zoomOK || state.activeRoute === id) && (!state.activeRoute || state.activeRoute === id);
			if (show && !stopLayer.hasLayer(r.stops)) stopLayer.addLayer(r.stops);
			if (!show && stopLayer.hasLayer(r.stops)) stopLayer.removeLayer(r.stops);
		}
	}

	// ---------- Автобусы ----------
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
		return `<div class="popup">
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
			root.classList.toggle('is-dimmed', !!state.activeRoute && state.activeRoute !== bus.data.route_id);
			root.classList.toggle('is-stopped', !bus.data.gps_unavailable && bus.data.status === 'at_stop');
			root.classList.toggle('is-gps-unavailable', Boolean(bus.data.gps_unavailable));
		}
	}

	function applySnapshot(snap) {
		if (snap.tick_ms) state.tickMs = snap.tick_ms;
		const second = Math.floor(Date.parse(snap.simulation_at) / 1000);
		if (Number.isFinite(second) && second !== simulationSecond) {
			simulationSecond = second;
			if (fleetSecond === null) updateTrafficSignals();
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
		el('stat-buses').textContent = vehicles.length;
		el('stat-moving').textContent = moving.length;
		el('stat-speed').textContent = Math.round(avg) + ' км/ч';
		el('stat-gps-panel').hidden = unavailable === 0;
		el('stat-gps').textContent = unavailable;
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
		requestAnimationFrame(animate);
	}

	// ---------- Поток положений ----------
	async function fetchJSON(url) {
		const res = await fetch(url, { headers: { Accept: 'application/json' } });
		if (!res.ok) throw new Error(`${url}: HTTP ${res.status}`);
		return res.json();
	}

	async function stream(onLive) {
		const res = await fetch(API + '/vehicles/stream', { headers: { Accept: 'application/json' } });
		if (!res.ok || !res.body) throw new Error('stream: HTTP ' + res.status);

		setStatus('live', 'В эфире: движение в реальном времени');
		onLive();
		const reader = res.body.pipeThrough(new TextDecoderStream()).getReader();
		let buf = '';
		for (;;) {
			const { value, done } = await reader.read();
			if (done) break;
			buf += value;
			let nl;
			while ((nl = buf.indexOf('\n')) >= 0) {
				const line = buf.slice(0, nl).trim();
				buf = buf.slice(nl + 1);
				if (!line) continue;
				const msg = JSON.parse(line);
				if (msg.error) throw new Error(msg.error.message || 'stream error');
				if (msg.result) applySnapshot(msg.result);
			}
		}
		throw new Error('stream closed');
	}

	async function streamForever() {
		let delay = 1000;
		for (;;) {
			try {
				await stream(() => { delay = 1000; });
			} catch (err) {
				console.warn('vehicles stream:', err);
				setStatus('error', 'Нет связи с сервером, переподключение…');
				// пока поток недоступен — хотя бы разовый снимок
				try {
					applySnapshot(await fetchJSON(API + '/vehicles'));
				} catch (_) { /* сервер недоступен */ }
				await new Promise((r) => setTimeout(r, delay));
				delay = Math.min(delay * 2, 15000);
			}
		}
	}

	async function main() {
		requestAnimationFrame(animate);
		loadTrafficSignals();
		for (;;) {
			try {
				await loadRoutes();
				break;
			} catch (err) {
				console.warn('routes:', err);
				setStatus('error', 'Сервер недоступен, повтор через 3 с…');
				await new Promise((r) => setTimeout(r, 3000));
			}
		}
		streamForever();
	}

	main();
})();
