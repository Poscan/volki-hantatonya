function attachTripDemo(map, liveLayers, setFleetClock, showFleetTab) {
	'use strict';

	const byID = (id) => document.getElementById('trip-' + id);
	const panel = document.getElementById('trip');
	const livePanel = byID('live');
	const selection = byID('live-selection');
	const overlay = L.layerGroup().addTo(map);
	const fleetMarkers = L.layerGroup();
	const localDateTime = new Intl.DateTimeFormat('ru-RU', {
		timeZone: 'Asia/Yekaterinburg', dateStyle: 'short', timeStyle: 'medium',
	});
	const timeFormat = new Intl.DateTimeFormat('ru-RU', {
		timeZone: 'Asia/Yekaterinburg', hour: '2-digit', minute: '2-digit', second: '2-digit',
	});
	const wholeMeters = new Intl.NumberFormat('ru-RU', { maximumFractionDigits: 0 });
	const waitSeconds = new Intl.NumberFormat('ru-RU', { maximumFractionDigits: 2 });
	const clock = (at) => at ? timeFormat.format(new Date(at)) : '—';
	const latLng = (point) => [point.lat, point.lon];
	const at = (sample) => Date.parse(sample.at);
	const insideDetour = (time, detour) => Date.parse(detour.from) <= time && time <= Date.parse(detour.to);

	function samplePositionOnMap(trip, index) {
		const sample = trip.telemetry[index];
		const time = at(sample);
		const road = trip.roadDetours?.find((detour) => insideDetour(time, detour));
		if (!road) {
			const unknownDetour = trip.injected?.some((event) => event.kind === 'deviation' && insideDetour(time, event))
				|| trip.report.deviations.some((event) => event.startIndex <= index && index <= event.endIndex);
			return unknownDetour ? undefined : latLng(sample.position);
		}
		// Project the display marker onto a segment of the known road path.
		// The observations used by the detector and exports stay untouched.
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

	function intersectsDetour(samples, event, detour) {
		return at(samples[event.startIndex]) <= Date.parse(detour.to) &&
			Date.parse(detour.from) <= at(samples[event.endIndex]);
	}
	const planColor = '#1565c0';
	const trackColor = '#087e69';
	const matchedColor = '#9343b4';
	const deviationColor = '#c6253b';
	const gapMs = 15000;
	const gpsUnavailableLabel = 'GPS недоступен';
	const stopStatuses = { on_time: 'Вовремя', late: 'Опоздание', early: 'Опережение', missed: 'Пропуск', pending: 'Ожидается' };
	const tripStatuses = { waiting: 'Ожидание GPS', running: 'В пути', completed: 'Завершён' };
	const eventNames = {
		late_start: 'Поздний выезд', deviation: 'Сход с маршрута',
		early_arrival: 'Раннее прибытие', late_arrival: 'Опоздание', missed_stop: 'Пропуск остановки',
		gps_noise: 'Шум GPS', gps_spike: 'Выброс GPS', gps_gap: 'Пропадание GPS',
	};
	let frame = 0;
	let request = 0;
	let currentTrip;
	let stream;
	let runId;
	let completedAt;
	let fleetBounds;
	let fleetAt;
	const countInput = byID('live-count');
	const intervalInput = byID('live-interval');
	const schedule = byID('live-schedule');
	const liveConfig = byID('live-config');
	const liveStatus = byID('live-status');
	const cancelFleet = byID('live-cancel');
	const fleetScenario = byID('live-scenario');
	const fleetEvents = byID('live-events');
	const fleetRules = byID('live-rules');
	const eventList = byID('live-event-list');
	const trips = new Map();
	const matchesByTrip = new WeakMap();
	const history = byID('live-history');
	const historyRun = byID('live-history-run');
	const historyOpen = byID('live-history-open');
	const historyStatus = byID('live-history-status');
	let historyLoad;

	function node(tag, value, parent) {
		const element = document.createElement(tag);
		element.textContent = value;
		if (parent) parent.appendChild(element);
		return element;
	}

	function range(event) {
		return event.from === event.to ? clock(event.from) : clock(event.from) + '–' + clock(event.to);
	}

	function eventDetails(event, stops) {
		const stop = stops[event.stopIndex]?.name;
		return [eventNames[event.kind] ?? event.kind, stop, range(event)].filter(Boolean).join(' · ');
	}

	function plannedSection(event) {
		const from = wholeMeters.format(event.plannedStart.distanceM);
		const to = wholeMeters.format(event.plannedEnd.distanceM);
		return 'По плану ' + (from === to ? from : from + ' → ' + to) + ' м от начала';
	}

	function scheduleToleranceText(rules) {
		if (!Number.isFinite(rules?.earlySeconds) || !Number.isFinite(rules?.lateSeconds)) return '';
		return '−' + rules.earlySeconds + ' / +' + rules.lateSeconds + ' с от плана';
	}

	function showReport(trip, box) {
		const report = trip.report;
		const finished = !trip.status || trip.status === 'completed';
		const scheduleOpen = box.querySelector('.trip__schedule')?.open;
		box.replaceChildren();
		const status = trip.gpsUnavailable ? gpsUnavailableLabel : tripStatuses[trip.status];
		const verdict = node('h2', finished ? (report.passed ? 'Зачёт' : 'Незачёт') : status, box);
		if (finished) verdict.className = report.passed ? 'trip__pass' : 'trip__fail';
		const identity = node('p', 'Рейс ' + trip.id + ' · автобус ' + trip.vehicleId, box);
		identity.className = 'trip__identity';
		if (trip.gpsUnavailable) node('p', 'Последняя точка GPS · ' + clock(trip.telemetry.at(-1)?.at), box);
		const percent = Math.round(report.visited / report.stops.length * 100);
		node('p', 'Остановки ' + report.visited + '/' + report.stops.length + ' (' + percent + '%) · сходы ' + report.deviations.length, box);
		if (trip.status) node('p', 'По плану ' + clock(trip.plannedAt) + ' · GPS-точек ' + trip.telemetry.length + ' · допуск ' + report.thresholdM + ' м', box);
		else node('p', 'Допуск от маршрута · ' + report.thresholdM + ' м', box);
		if (report.signalWait) {
			const { matched, plannedSeconds, actualSeconds } = report.signalWait;
			const line = matched
				? 'Ожидание на светофорах · план ' + waitSeconds.format(plannedSeconds) + ' с · факт ' + waitSeconds.format(actualSeconds) + ' с. Плановое ожидание входит в график остановок.'
				: 'Светофоры включены · для траектории нет данных о проездах.';
			node('p', line, box);
		}
		const reasons = [];
		if (report.deviations.length) reasons.push('обнаружены сходы с маршрута');
		for (const [status, label] of [['late', 'опоздания'], ['early', 'опережения'], ['missed', 'пропуски остановок']]) {
			const count = report.stops.filter((stop) => stop.status === status).length;
			if (count) reasons.push(label + ' — ' + count);
		}
		if (reasons.length || finished) node('p', reasons.join(', ') || 'Все остановки пройдены вовремя. Сходов нет.', box);
		const events = node('ul', '', box);
		for (const event of report.deviations) {
			const start = trip.telemetry[event.startIndex];
			const end = trip.telemetry[event.endIndex];
			const item = node('li', '', events);
			const label = [
				clock(start.at) + '–' + clock(end.at), event.durationSeconds + ' с',
				'до ' + wholeMeters.format(event.maxDistanceM) + ' м от плана', event.street,
				event.plannedStart && event.plannedEnd ? plannedSection(event) :
					'GPS-точки ' + (event.startIndex + 1) + '–' + (event.endIndex + 1),
			].filter(Boolean).join(' · ');
			const button = node('button', label, item);
			button.type = 'button';
			button.className = 'link-btn';
			const focus = event.plannedPeak?.position ?? event.plannedStart?.position ?? start.position;
			button.addEventListener('click', () => map.setView(latLng(focus), 15));
		}
		if (finished && report.deviations.some((event) =>
			!trip.roadDetours?.some((detour) => intersectsDetour(trip.telemetry, event, detour)))) {
			node('p', 'У части сходов нет сохранённой дорожной геометрии. Их параметры доступны в отчёте.', box);
		}

		const stops = node('details', '', box);
		stops.className = 'trip__schedule';
		stops.open = Boolean(scheduleOpen);
		node('summary', 'График остановок', stops);
		const tolerance = scheduleToleranceText(report);
		if (tolerance) node('p', 'Допуск ' + tolerance, stops);
		const list = node('ul', '', stops);
		for (const stop of report.stops) {
			const delta = stop.actual && stop.deltaSeconds
				? ' (' + (stop.deltaSeconds > 0 ? '+' : '') + stop.deltaSeconds + ' с)' : '';
			node('li', stop.name + ' · ' + clock(stop.planned) + ' → ' + clock(stop.actual) +
				delta + ' · ' + stopStatuses[stop.status], list);
		}

		if (trip.status) showComparison(trip.comparison, report, box);
		if (trip.injected?.length) {
			const truth = node('details', '', box);
			node('summary', 'Заложенные события', truth);
			const labels = node('ul', '', truth);
			for (const event of trip.injected) {
				node('li', eventDetails(event, report.stops), labels);
			}
		}
	}

	function showComparison(comparison, report, box) {
		const section = node('section', '', box);
		node('h3', 'Сверка с разметкой', section);
		if (!comparison) {
			node('p', 'Результат сверки появится после финиша.', section);
			return;
		}
		const active = scheduleToleranceText(report);
		node('p', active ? 'Допуски проверки · ' + active : 'Допуски проверки расписания не сохранены.', section);
		const reference = scheduleToleranceText(comparison.reference?.schedule);
		const presetShift = comparison.reference?.presetLateShiftSeconds;
		if (reference) {
			node('p', 'Допуски эталонной разметки · ' + reference, section);
		} else if (Number.isFinite(presetShift)) {
			node('p', 'Эталонная разметка · в сценарии с нарушениями базовый сдвиг выезда +' + presetShift + ' с.', section);
		} else {
			node('p', 'Допуски эталонной разметки не сохранены.', section);
		}

		const { thresholdM, minDeviationSeconds, minStopFraction, stops } = report;
		const otherRules = [];
		if (Number.isFinite(thresholdM) && Number.isFinite(minDeviationSeconds)) {
			otherRules.push('порог схода ' + thresholdM + ' м, от ' + minDeviationSeconds + ' с');
		}
		if (Number.isFinite(minStopFraction)) {
			const percent = minStopFraction.toLocaleString('ru-RU', { style: 'percent', maximumFractionDigits: 6 });
			otherRules.push('минимум ' + percent + ' остановок');
		}
		if (otherRules.length) node('p', 'Правила проверки · ' + otherRules.join(' · '), section);

		const matchTolerance = comparison.scheduleMatchToleranceSeconds;
		if (Number.isFinite(matchTolerance)) {
			node('p', 'Сопоставление событий расписания · до ' + matchTolerance +
				' с между интервалами, если хотя бы у одного события нет индекса остановки.', section);
		}
		const matches = comparison.matches ?? [];
		const missed = comparison.missed ?? [];
		const falsePositives = comparison.falsePositives ?? [];
		node('p', 'Совпадения · ' + matches.length + ' / Пропуски · ' + missed.length + ' / Ложные срабатывания · ' + falsePositives.length, section);
		const list = node('ul', '', section);
		for (const { detected, label } of matches) node('li', 'Совпадение · ' + eventDetails(detected, stops) + ' / разметка ' + range(label), list);
		for (const label of missed) node('li', 'Пропуск · разметка · ' + eventDetails(label, stops), list);
		for (const detected of falsePositives) node('li', 'Ложное срабатывание · ' + eventDetails(detected, stops), list);
	}

	const matchMessages = {
		disabled: 'Привязка GPS на сервере отключена.',
		busy: 'OSRM занят. Повторите запрос.',
		unavailable: 'OSRM недоступен. На карте показан исходный GPS.',
		no_match: 'OSRM не нашёл подходящего пути.',
		too_large: 'GPS-трек превышает лимит привязки.',
	};

	function updateMatchControls(live) {
		const trip = live ? trips.get(selection.value) : currentTrip;
		const state = matchesByTrip.get(trip);
		const prefix = live ? 'live-' : '';
		const button = byID(prefix + 'match');
		const status = byID(prefix + 'match-status');
		const result = state?.result;
		const shown = Boolean(result?.segments?.length && state.visible);
		button.disabled = !trip || (live && trip.status !== 'completed') || trip.telemetry.length < 2 || Boolean(state?.loading);
		button.textContent = shown ? 'Скрыть трек по дорогам' : 'Показать трек по дорогам';
		button.setAttribute('aria-pressed', String(shown));
		const coverage = result?.segments?.length ?
			'OSRM · ' + result.matched + ' из ' + result.total + ' GPS-точек · участков: ' + result.segments.length +
			(result.status === 'partial' ? ' · частичная привязка' : '') : '';
		status.textContent = state?.loading ? 'Привязываем GPS к дорогам…' : coverage || matchMessages[result?.status] || '';
		status.hidden = !status.textContent;
	}

	async function toggleTrackMatch(live) {
		const trip = live ? trips.get(selection.value) : currentTrip;
		if (!trip) return;
		const redraw = () => {
			if (live ? trip !== trips.get(selection.value) : trip !== currentTrip) return;
			updateMatchControls(live);
			if (live) drawLive(false, true);
		else if (!panel.hidden) {
				stopReplay();
				drawTrip(trip, false);
			}
		};
		const state = matchesByTrip.get(trip) ?? {};
		matchesByTrip.set(trip, state);
		if (state.result?.segments?.length) {
			state.visible = !state.visible;
			redraw();
			return;
		}
		state.loading = true;
		updateMatchControls(live);
		try {
			const response = live && completedAt ?
				await fetch('/api/v1/demo/runs/' + encodeURIComponent(runId) + '/trips/' + encodeURIComponent(trip.id) + '/track-match') :
				await fetch('/api/v1/demo/track-match', {
					method: 'POST', headers: { 'Content-Type': 'application/json' },
					body: JSON.stringify({ samples: trip.telemetry }),
				});
			state.result = response.ok ? await response.json() : { status: response.status === 413 ? 'too_large' : 'unavailable' };
			state.visible = true;
		} catch {
			state.result = { status: 'unavailable' };
		} finally {
			state.loading = false;
			redraw();
		}
	}

	byID('match').addEventListener('click', () => toggleTrackMatch(false));
	byID('live-match').addEventListener('click', () => toggleTrackMatch(true));

	function drawTrip(trip, fit = true) {
		overlay.clearLayers();
		if (!trip.status) map.removeLayer(fleetMarkers);
		for (const layer of liveLayers) map.removeLayer(layer);
		const plan = L.polyline(trip.path.map(latLng), { color: planColor, weight: 7 }).addTo(overlay);
		const matched = matchesByTrip.get(trip);
		if (matched?.visible) {
			for (const segment of matched.result.segments ?? []) {
				L.polyline(segment.geometry.map(latLng), {
					color: matchedColor, weight: 5, opacity: 0.95, interactive: false, smoothFactor: 0,
				}).addTo(overlay);
			}
		}
		const tracks = [];
		let track;
		const blocked = [
			...(trip.roadDetours ?? []),
			...(trip.injected ?? []).filter((event) => event.kind === 'deviation'),
		].map(({ from, to }) => [Date.parse(from), Date.parse(to)]);
		for (const event of trip.report.deviations) {
			blocked.push([at(trip.telemetry[event.startIndex]), at(trip.telemetry[event.endIndex])]);
		}
		for (let i = 0; i < trip.telemetry.length; i++) {
			const sample = trip.telemetry[i];
			const time = at(sample);
			if (blocked.some(([from, to]) => from <= time && time <= to)) {
				track = undefined;
				continue;
			}
			if (!track || time - at(trip.telemetry[i - 1]) > gapMs) {
				track = [];
				tracks.push(track);
			}
			track.push(latLng(sample.position));
		}
		L.polyline(tracks, { color: trackColor, weight: 3, dashArray: '6 4' }).addTo(overlay);
		const bounds = plan.getBounds();
		const latest = trip.telemetry.at(-1);
		for (const detour of trip.roadDetours ?? []) {
			if (!latest || at(latest) < Date.parse(detour.from)) break;
			const detected = trip.report.deviations.some((event) => intersectsDetour(trip.telemetry, event, detour));
			const layer = L.polyline(detour.path.map(latLng), {
				color: detected ? deviationColor : trackColor,
				weight: 5, smoothFactor: 0, className: 'trip-road-detour',
			}).bindTooltip(detected ? 'Дорожный объезд со сходом' : 'Дорожный объезд').addTo(overlay);
			bounds.extend(layer.getBounds());
		}

		for (const stop of trip.report.stops) {
			const marker = L.circleMarker(latLng(stop.position), {
				radius: 4, color: planColor, fillColor: '#ffffff', fillOpacity: 1,
			}).addTo(overlay);
			marker.bindTooltip(node('span', stop.name + ' · ' + stopStatuses[stop.status]));
		}
		for (const event of trip.report.deviations) {
			for (const [index, label] of [[event.startIndex, 'Начало схода'], [event.endIndex, 'Конец схода']]) {
				const location = samplePositionOnMap(trip, index);
				if (location) L.circleMarker(location, { radius: 5, color: deviationColor }).bindTooltip(label).addTo(overlay);
			}
			for (const [reference, label] of [
				[event.plannedStart, 'Начало схода по плану'],
				[event.plannedEnd, 'Конец схода по плану'],
				[event.plannedPeak, 'Максимальное удаление · точка на плане'],
			]) {
				if (!reference) continue;
				L.circleMarker(latLng(reference.position), {
					radius: 6, color: '#fff', weight: 2, fillColor: planColor, fillOpacity: 1,
				}).bindTooltip(label + ' · ' + wholeMeters.format(reference.distanceM) + ' м от начала').addTo(overlay);
			}
		}
		if (fit) fitBounds(bounds);
	}

	function fitBounds(bounds) {
		if (!bounds?.isValid()) return;
		map.fitBounds(bounds, {
			paddingTopLeft: [window.innerWidth > 640 ? 350 : 20, 20],
			paddingBottomRight: [20, window.innerWidth > 640 ? 20 : window.innerHeight * 0.55],
		});
	}

	function busLabel(trip) {
		return '№ ' + trip.routeNumber + ' · автобус ' + trip.vehicleId.slice(-3);
	}

	function selectLiveTrip(fit = true) {
		const trip = trips.get(selection.value);
		if (!trip) return;
		showReport(trip, byID('live-report'));
		updateMatchControls(true);
		drawLive(fit, true);
	}

	function drawLive(fit = false, redraw = false) {
		const selected = trips.get(selection.value);
		if (!selected || livePanel.hidden) return;
		if (redraw) drawTrip(selected, fit);
		fleetMarkers.addTo(map);
		for (const trip of trips.values()) {
			const position = trip.telemetry.length && samplePositionOnMap(trip, trip.telemetry.length - 1);
			const finished = trip.status === 'completed';
			if (!position) {
				if (trip.marker) fleetMarkers.removeLayer(trip.marker);
				continue;
			}
			const unavailable = Boolean(trip.gpsUnavailable);
			const color = unavailable ? '#716458' : finished ? (trip.report.passed ? trackColor : deviationColor) : planColor;
			const radius = trip === selected ? 8 : 6;
			if (!trip.marker) {
				trip.marker = L.circleMarker(position, { color: '#fff', weight: 2, fillOpacity: 1 })
					.on('click', () => {
						selection.value = trip.id;
						selectLiveTrip();
					});
			}
			if (trip.markerGPSUnavailable !== unavailable) {
				const label = unavailable ? busLabel(trip) + ' · ' + gpsUnavailableLabel : busLabel(trip);
				trip.marker.unbindTooltip().bindTooltip(node('span', label), {
					direction: 'top', offset: [0, -5], permanent: unavailable,
					className: unavailable ? 'trip-gps-lost' : '',
				});
				trip.markerGPSUnavailable = unavailable;
			}
			trip.marker.setLatLng(position).setRadius(radius).setStyle({ fillColor: color, dashArray: unavailable ? '3 2' : null });
			fleetMarkers.addLayer(trip.marker);
		}
		if (selected.marker && fleetMarkers.hasLayer(selected.marker)) selected.marker.bringToFront();
	}

	function resetMap() {
		overlay.clearLayers();
		map.removeLayer(fleetMarkers);
		for (const layer of liveLayers) layer.addTo(map);
	}

	function stopReplay() {
		cancelAnimationFrame(frame);
		byID('replay').textContent = 'Проиграть трек';
	}

	byID('replay').addEventListener('click', () => {
		if (byID('replay').textContent === 'Остановить') {
			stopReplay();
			drawTrip(currentTrip);
			return;
		}
		drawTrip(currentTrip);
		const samples = currentTrip.telemetry;
		const start = at(samples[0]);
		const duration = at(samples[samples.length - 1]) - start;
		const marker = L.circleMarker(latLng(samples[0].position), {
			color: '#fff', fillColor: trackColor, fillOpacity: 1, radius: 8,
		});
		const started = performance.now();
		let index = 0;
		byID('replay').textContent = 'Остановить';
		function animate(now) {
			const elapsed = Math.min(1, (now - started) / 20000);
			const instant = start + duration * elapsed;
			while (index + 1 < samples.length && at(samples[index + 1]) <= instant) index++;
			const position = samplePositionOnMap(currentTrip, index);
			if (position && instant - at(samples[index]) <= gapMs) {
				marker.setLatLng(position);
				overlay.addLayer(marker);
			} else {
				overlay.removeLayer(marker);
			}
			if (elapsed < 1) frame = requestAnimationFrame(animate);
			else stopReplay();
		}
		frame = requestAnimationFrame(animate);
	});

	function syncPanel() {
		stopReplay();
		setFleetClock(livePanel.hidden ? undefined : fleetAt);
		if (!livePanel.hidden && selection.value) {
			drawLive(false, true);
			fitBounds(fleetBounds);
		} else if (!panel.hidden && currentTrip) {
			drawTrip(currentTrip);
		} else {
			resetMap();
		}
		if (history.hidden) historyLoad?.abort();
		else refreshHistory();
	}
	selection.addEventListener('change', () => selectLiveTrip());
	byID('live-fit').addEventListener('click', () => fitBounds(fleetBounds));

	function syncScheduleMode() {
		const useSchedule = byID('live-mode').value === 'schedule';
		byID('live-interval-fields').hidden = useSchedule;
		byID('live-start').disabled = useSchedule;
		intervalInput.disabled = useSchedule;
		byID('live-schedule-field').hidden = !useSchedule;
		schedule.disabled = !useSchedule;
	}

	countInput.addEventListener('input', () => {
		intervalInput.max = Math.floor(86400 / Math.max(1, Number(countInput.value) - 1));
		schedule.setCustomValidity('');
		for (const field of eventList.querySelectorAll('[name="trips"]')) field.setCustomValidity('');
	});
	schedule.addEventListener('input', () => schedule.setCustomValidity(''));
	byID('live-mode').addEventListener('change', syncScheduleMode);
	syncScheduleMode();

	function localDeparture(value) {
		const local = value.replace(' ', 'T');
		if (!/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}(?::\d{2})?$/.test(local)) return null;
		const full = local.length === 16 ? local + ':00' : local;
		const parsed = new Date(full + 'Z');
		if (!Number.isFinite(+parsed) || parsed.toISOString().slice(0, 19) !== full || parsed.getUTCFullYear() < 1 ||
			parsed.getUTCFullYear() > 9998) return null;
		return full + '+05:00';
	}

	const trafficSignals = byID('live-traffic-signals');
	const randomGPS = byID('live-random-gps');
	const gpsSeed = byID('live-gps-seed');

	function syncScenario() {
		const custom = fleetScenario.value === 'custom';
		fleetEvents.hidden = fleetEvents.disabled = !custom;
		fleetRules.hidden = fleetRules.disabled = !custom;
		byID('live-traffic-signals-field').hidden = trafficSignals.disabled = !custom;
		byID('live-gps-seed-field').hidden = gpsSeed.disabled = !custom && !randomGPS.checked;
	}
	fleetScenario.addEventListener('change', syncScenario);
	randomGPS.addEventListener('change', syncScenario);
	gpsSeed.addEventListener('input', () => gpsSeed.setCustomValidity(''));
	syncScenario();

	const eventIntensities = {
		early: ['Множитель скорости (2)', 1.01, 4],
		traffic: ['Множитель скорости (0,5)', 0.1, 0.99],
		gps_noise: ['Максимальное смещение, м (20)', 1, 1000],
		gps_spike: ['Смещение точки, м (400)', 1, 1000],
		deviation: ['Удаление, которое нужно превысить, м (125)', 1, 1000],
	};

	function numberEvents() {
		for (const [index, row] of Array.from(eventList.children).entries()) {
			row.querySelector('legend').textContent = 'Событие ' + (index + 1);
		}
	}

	byID('live-add-event').addEventListener('click', () => {
		const row = byID('live-event-template').content.firstElementChild.cloneNode(true);
		const field = (name) => row.querySelector('[name="' + name + '"]');
		const tripNumbers = field('trips');
		tripNumbers.addEventListener('input', () => tripNumbers.setCustomValidity(''));
		field('kind').addEventListener('change', () => {
			const kind = field('kind').value;
			const duration = field('durationSeconds');
			duration.disabled = kind === 'gps_spike';
			duration.closest('label').hidden = duration.disabled;
			duration.min = kind === 'deviation' ? 10 : 5;

			const intensity = field('intensity');
			const label = intensity.closest('label');
			const settings = eventIntensities[kind];
			label.hidden = intensity.disabled = !settings;
			intensity.value = '';
			if (settings) {
				const [caption, min, max] = settings;
				label.querySelector('span').textContent = caption;
				intensity.min = min;
				intensity.max = max;
			}
		});
		row.querySelector('button').addEventListener('click', () => {
			const next = row.nextElementSibling ?? row.previousElementSibling;
			row.remove();
			numberEvents();
			(next?.querySelector('[name="trips"]') ?? byID('live-add-event')).focus();
		});
		eventList.append(row);
		numberEvents();
		tripNumbers.focus();
	});

	function parseTripNumbers(value, count) {
		const trips = new Set();
		for (const group of value.split(',')) {
			const range = /^(\d+)(?:\s*[-–]\s*(\d+))?$/.exec(group.trim());
			if (!range) return null;
			const first = Number(range[1]);
			const last = Number(range[2] ?? range[1]);
			if (first < 1 || last > count || first > last) return null;
			for (let trip = first; trip <= last; trip++) {
				if (trips.has(trip)) return null;
				trips.add(trip);
			}
		}
		return [...trips];
	}

	function readFleetEvents(count) {
		const events = [];
		for (const row of eventList.children) {
			const field = (name) => row.querySelector('[name="' + name + '"]');
			const tripNumbers = field('trips');
			const trips = parseTripNumbers(tripNumbers.value, count);
			if (!trips) {
				tripNumbers.setCustomValidity('Укажите номера от 1 до ' + count + ' без повторов. Диапазон записывается по возрастанию.');
				tripNumbers.reportValidity();
				return null;
			}
			const event = { trips, kind: field('kind').value, atSeconds: field('atSeconds').valueAsNumber };
			const duration = field('durationSeconds');
			const intensity = field('intensity');
			if (!duration.disabled) event.durationSeconds = duration.valueAsNumber;
			if (!intensity.disabled && intensity.value !== '') event.intensity = intensity.valueAsNumber;
			events.push(event);
		}
		return events;
	}

	byID('live-form').addEventListener('submit', (event) => {
		event.preventDefault();
		const count = countInput.valueAsNumber;
		const speed = byID('live-speed').valueAsNumber;
		const routeIds = Array.from(byID('live-routes').selectedOptions, (route) => route.value);
		const params = new URLSearchParams({ count, speed });
		for (const id of routeIds) params.append('route_id', id);
		const launch = { count, speed, routeIds };
		if (!schedule.disabled) {
			const departures = schedule.value.trim().split(/\r?\n/).map((line) => localDeparture(line.trim()));
			const times = departures.map(Date.parse);
			if (departures.length !== count || departures.some((value) => !value) ||
				Math.max(...times) - Math.min(...times) > 86400000) {
				schedule.setCustomValidity('Укажите время выезда для каждого автобуса. Размах расписания — до 24 часов.');
				schedule.reportValidity();
				return;
			}
			for (const departure of departures) params.append('departure', departure);
			launch.departures = departures;
		} else {
			const departure = localDeparture(byID('live-start').value);
			if (!departure) {
				liveStatus.textContent = 'Укажите дату первого выезда с годом от 1 до 9998.';
				return;
			}
			params.set('start_at', departure);
			params.set('start_interval_s', intervalInput.value);
			launch.startAt = departure;
			launch.startIntervalSeconds = intervalInput.valueAsNumber;
		}
		let seed;
		if (!gpsSeed.disabled) {
			seed = BigInt(gpsSeed.value);
			if (seed > 18446744073709551615n) {
				gpsSeed.setCustomValidity('Максимальное значение seed — 18446744073709551615.');
				gpsSeed.reportValidity();
				return;
			}
		}
		if (fleetScenario.value === 'custom') {
			const events = readFleetEvents(count);
			if (!events) return;
			const rules = {};
			for (const input of fleetRules.querySelectorAll('input')) {
				if (input.value !== '') rules[input.name] = input.valueAsNumber;
			}
			const settings = { ...launch, trafficSignals: trafficSignals.checked, randomGPSGaps: randomGPS.checked, events, rules };
			// Go expects an unquoted uint64. BigInt preserves it through serialization.
			const body = '{"seed":' + seed.toString() + ',' + JSON.stringify(settings).slice(1);
			startFleet({
				method: 'POST', headers: { 'Content-Type': 'application/json' }, body,
			}, undefined, settings.trafficSignals);
		} else {
			if (randomGPS.checked) params.set('gps_gap_seed', seed.toString());
			startFleet({}, params);
		}
	});
	byID('live-quick').addEventListener('click', () => startFleet({}, new URLSearchParams({ speed: '600' })));

	function stopFleet() {
		const active = stream;
		stream = undefined;
		active?.abort();
		if (document.activeElement === cancelFleet) liveConfig.querySelector('summary').focus();
		cancelFleet.hidden = true;
		historyOpen.disabled = !historyRun.value || Boolean(historyLoad);
	}

	cancelFleet.addEventListener('click', () => {
		stopFleet();
		liveStatus.textContent = 'Прогон остановлен.';
	});

	function clearFleetResult() {
		trips.clear();
		fleetMarkers.clearLayers();
		fleetBounds = L.latLngBounds([]);
		runId = completedAt = fleetAt = undefined;
		setFleetClock();
		selection.replaceChildren();
		byID('live-report').replaceChildren();
		byID('live-result').hidden = true;
		byID('live-export').hidden = true;
		if (!livePanel.hidden) resetMap();
	}

	async function startFleet(options, params, useTrafficSignals = false) {
		const focusCancel = liveConfig.contains(document.activeElement);
		historyLoad?.abort();
		stopFleet();
		liveConfig.open = false;
		clearFleetResult();
		const controller = new AbortController();
		stream = controller;
		historyOpen.disabled = true;
		cancelFleet.hidden = false;
		if (focusCancel) cancelFleet.focus();
		liveStatus.textContent = 'Подключаемся к симуляции…';
		const url = '/api/v1/demo/trips/stream' + (params ? '?' + params : '');
		try {
			const response = await fetch(url, { ...options, signal: controller.signal });
			if (!response.ok) {
				const message = (await response.text()).trim();
				throw new Error('HTTP ' + response.status + (message ? ' · ' + message : ''));
			}
			if (!response.body || response.headers.get('Content-Type')?.split(';')[0].trim().toLowerCase() !== 'text/event-stream') {
				throw new Error('Сервер не открыл поток симуляции.');
			}
			for await (const data of readFleetEventsStream(response.body)) {
				if (stream !== controller) return;
				const frame = JSON.parse(data);
				if (useTrafficSignals) {
					fleetAt = frame.completedAt ?? frame.at;
					if (!livePanel.hidden) setFleetClock(fleetAt);
				}
				showFleetFrame(frame);
				if (frame.done) {
					completedAt = frame.completedAt;
					liveStatus.textContent = 'Прогон завершён · ' + localDateTime.format(new Date(completedAt)) + ' (Сургут, время симуляции)';
					byID('live-export').hidden = false;
					if (!history.hidden) refreshHistory();
					return;
				}
			}
			throw new Error('Поток завершился до получения итога. Запустите новый прогон.');
		} catch (error) {
			if (stream === controller) liveStatus.textContent = 'Ошибка прогона · ' + error.message;
		} finally {
			if (stream === controller) stopFleet();
		}
	}

	function showFleetFrame(frame) {
		if (frame.plans) {
			runId = frame.runId;
			byID('live-id').textContent = 'Прогон ' + runId;
			byID('live-bar').max = frame.plans.length;
			for (const plan of frame.plans) {
				const option = new Option('', plan.id);
				trips.set(plan.id, { plan, ...plan, option, telemetry: [] });
				selection.add(option);
				for (const point of plan.path) fleetBounds.extend(latLng(point));
			}
			liveStatus.textContent = 'Симуляция запущена';
		}
		for (const { id, samples, ...update } of frame.updates) {
			const trip = trips.get(id);
			trip.telemetry.push(...samples);
			trip.lastUpdate = update;
			Object.assign(trip, update);
			const result = trip.gpsUnavailable ? gpsUnavailableLabel :
				trip.status === 'completed' ? (trip.report.passed ? 'Зачёт' : 'Незачёт') : tripStatuses[trip.status];
			trip.option.text = busLabel(trip) + ' · ' + result;
		}
		const totals = { waiting: 0, running: 0, completed: 0, passed: 0, gpsUnavailable: 0 };
		for (const trip of trips.values()) {
			totals[trip.status]++;
			if (trip.report.passed) totals.passed++;
			if (trip.gpsUnavailable) totals.gpsUnavailable++;
		}
		byID('live-bar').value = totals.completed;
		byID('live-progress').textContent = clock(frame.at) + ' · завершено ' + totals.completed + '/' + trips.size +
			' · в пути ' + totals.running + ' · ожидают ' + totals.waiting +
			' · зачёт ' + totals.passed + ' · незачёт ' + (totals.completed - totals.passed) +
			(totals.gpsUnavailable ? ' · ' + gpsUnavailableLabel + ' · ' + totals.gpsUnavailable : '');
		const selectedChanged = frame.updates.some(({ id }) => id === selection.value);
		if (selectedChanged) {
			showReport(trips.get(selection.value), byID('live-report'));
			updateMatchControls(true);
		}
		byID('live-result').hidden = false;
		drawLive(false, selectedChanged);
		if (frame.plans && !livePanel.hidden) fitBounds(fleetBounds);
	}

	async function refreshHistory() {
		try {
			const response = await fetch('/api/v1/demo/runs');
			if (!response.ok) throw new Error();
			const { runs } = await response.json();
			const selected = historyRun.value;
			historyRun.replaceChildren(...runs.map((run) => new Option(
				localDateTime.format(new Date(run.completedAt)) + ' · рейсов: ' + run.tripCount, run.id,
			)));
			if (runs.some((run) => run.id === selected)) historyRun.value = selected;
			historyRun.disabled = !runs.length;
			historyOpen.disabled = !runs.length || Boolean(stream || historyLoad);
			historyStatus.textContent = runs.length ? '' : 'Сохранённых прогонов пока нет.';
		} catch {
			historyStatus.textContent = 'Не удалось загрузить историю.';
		}
	}
	historyOpen.addEventListener('click', async () => {
		if (stream || historyLoad || !historyRun.value) return;
		const controller = new AbortController();
		historyLoad = controller;
		historyOpen.disabled = historyRun.disabled = true;
		historyStatus.textContent = 'Открываем прогон…';
		try {
			const response = await fetch('/api/v1/demo/runs/' + encodeURIComponent(historyRun.value), { signal: controller.signal });
			if (!response.ok) throw new Error();
			const run = await response.json();
			if (controller.signal.aborted) return;
			clearFleetResult();
			completedAt = run.simulationFinishedAt;
			showFleetFrame({
				runId: run.id, at: completedAt,
				plans: run.trips.map((trip) => trip.plan),
				updates: run.trips.map(({ plan, ...trip }) => ({ ...trip, id: plan.id, status: 'completed' })),
			});
			liveStatus.textContent = 'Прогон завершён · ' + localDateTime.format(new Date(completedAt)) + ' (Сургут, время симуляции)';
			byID('live-export').hidden = false;
			historyStatus.textContent = '';
			showFleetTab();
		} catch {
			historyStatus.textContent = controller.signal.aborted ? '' : 'Не удалось открыть прогон.';
		} finally {
			historyLoad = undefined;
			historyRun.disabled = !historyRun.value;
			historyOpen.disabled = !historyRun.value || Boolean(stream);
		}
	});

	byID('live-export').addEventListener('click', () => {
		if (!completedAt) return;
		const result = { runId, completedAt, plans: [], trips: [] };
		for (const { plan, telemetry, lastUpdate } of trips.values()) {
			result.plans.push(plan);
			result.trips.push({ id: plan.id, ...lastUpdate, samples: telemetry });
		}
		const url = URL.createObjectURL(new Blob([JSON.stringify(result)], { type: 'application/json' }));
		const download = document.createElement('a');
		download.href = url;
		download.download = runId + '.json';
		download.click();
		setTimeout(() => URL.revokeObjectURL(url), 1000);
	});

	byID('form').addEventListener('submit', async (event) => {
		event.preventDefault();
		const generation = ++request;
		const params = new URLSearchParams({
			route_id: byID('route').value, scenario: byID('scenario').value, threshold_m: byID('threshold').value,
		});
		const url = '/api/v1/demo/trip?' + params;
		stopReplay();
		const status = byID('status');
		status.hidden = false;
		status.textContent = 'Проверяем рейс…';
		try {
			const response = await fetch(url);
			if (!response.ok) throw new Error(await response.text());
			const trip = await response.json();
			if (generation !== request) return;
			currentTrip = trip;
			updateMatchControls(false);
			showReport(trip, byID('report'));
			if (!panel.hidden) drawTrip(trip);
			const download = byID('export');
			download.href = url;
			download.download = trip.id + '.json';
			byID('result').hidden = false;
			status.hidden = true;
		} catch (error) {
			if (generation !== request) return;
			status.textContent = 'Ошибка проверки: ' + error.message;
		}
	});

	function setRoutes(routes) {
		const select = byID('route');
		const options = routes.map((route) => new Option('№ ' + route.number + ' · ' + route.name, route.id));
		select.replaceChildren(...options);
		byID('live-routes').replaceChildren(...options.map((option) => new Option(option.text, option.value)));
		byID('run').disabled = !routes.length;
		byID('live-run').disabled = !routes.length;
		byID('live-quick').disabled = !routes.length;
	}

	return { setRoutes, syncPanel };
}

async function* readFleetEventsStream(body) {
	const reader = body.getReader();
	const decoder = new TextDecoder();
	let buffer = '';
	let data = [];
	let type = '';
	try {
		while (true) {
			const { value, done } = await reader.read();
			buffer += decoder.decode(value, { stream: !done });
			// A CR at a chunk boundary may be the first half of CRLF.
			const lineEnding = done ? /\r\n|[\r\n]/g : /\r\n|\r(?![\n]|$)|\n/g;
			let offset = 0;
			for (const ending of buffer.matchAll(lineEnding)) {
				const line = buffer.slice(offset, ending.index);
				offset = ending.index + ending[0].length;
				if (!line) {
					if (data.length && (!type || type === 'message')) yield data.join('\n');
					data = [];
					type = '';
					continue;
				}
				const colon = line.indexOf(':');
				const field = colon === -1 ? line : line.slice(0, colon);
				const value = colon === -1 ? '' : line.slice(colon + 1).replace(/^ /, '');
				if (field === 'data') data.push(value);
				if (field === 'event') type = value;
			}
			buffer = buffer.slice(offset);
			if (done) return;
		}
	} finally {
		reader.releaseLock();
	}
}
