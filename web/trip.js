function attachTripDemo(map, liveLayers) {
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
	const clock = (at) => at ? timeFormat.format(new Date(at)) : '—';
	const latLng = (point) => [point.lat, point.lon];
	const at = (sample) => Date.parse(sample.at);
	const planColor = '#1565c0';
	const trackColor = '#087e69';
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
	const countInput = byID('live-count');
	const intervalInput = byID('live-interval');
	const schedule = byID('live-schedule');
	const trips = new Map();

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

		const stops = node('details', '', box);
		stops.className = 'trip__schedule';
		stops.open = Boolean(scheduleOpen);
		node('summary', 'График остановок', stops);
		node('p', 'Допуск −' + report.earlySeconds + ' / +' + report.lateSeconds + ' с', stops);
		const list = node('ul', '', stops);
		for (const stop of report.stops) {
			const delta = stop.actual && stop.deltaSeconds
				? ' (' + (stop.deltaSeconds > 0 ? '+' : '') + stop.deltaSeconds + ' с)' : '';
			node('li', stop.name + ' · ' + clock(stop.planned) + ' → ' + clock(stop.actual) +
				delta + ' · ' + stopStatuses[stop.status], list);
		}

		if (trip.status) showComparison(trip.comparison, report.stops, box);
		if (trip.injected?.length) {
			const truth = node('details', '', box);
			node('summary', 'Заложенные события', truth);
			const labels = node('ul', '', truth);
			for (const event of trip.injected) {
				node('li', eventDetails(event, report.stops), labels);
			}
		}
	}

	function showComparison(comparison, stops, box) {
		const section = node('section', '', box);
		node('h3', 'Сверка с разметкой', section);
		if (!comparison) {
			node('p', 'Результат сверки появится после финиша.', section);
			return;
		}
		const { matches, missed, falsePositives } = comparison;
		node('p', 'Совпадения · ' + matches.length + ' / Пропуски · ' + missed.length + ' / Ложные срабатывания · ' + falsePositives.length, section);
		const list = node('ul', '', section);
		for (const { detected, label } of matches) node('li', 'Совпадение · ' + eventDetails(detected, stops) + ' / разметка ' + range(label), list);
		for (const label of missed) node('li', 'Пропуск · разметка · ' + eventDetails(label, stops), list);
		for (const detected of falsePositives) node('li', 'Ложное срабатывание · ' + eventDetails(detected, stops), list);
	}

	function drawTrip(trip, fit = true) {
		overlay.clearLayers();
		if (!trip.status) map.removeLayer(fleetMarkers);
		for (const layer of liveLayers) map.removeLayer(layer);
		const plan = L.polyline(trip.path.map(latLng), { color: planColor, weight: 7 }).addTo(overlay);
		const tracks = [[]];
		for (let i = 0; i < trip.telemetry.length; i++) {
			const sample = trip.telemetry[i];
			if (i > 0 && at(sample) - at(trip.telemetry[i - 1]) > gapMs) tracks.push([]);
			tracks[tracks.length - 1].push(latLng(sample.position));
		}
		L.polyline(tracks, { color: trackColor, weight: 3, dashArray: '6 4' }).addTo(overlay);

		for (const stop of trip.report.stops) {
			const marker = L.circleMarker(latLng(stop.position), {
				radius: 4, color: planColor, fillColor: '#ffffff', fillOpacity: 1,
			}).addTo(overlay);
			marker.bindTooltip(node('span', stop.name + ' · ' + stopStatuses[stop.status]));
		}
		for (const event of trip.report.deviations) {
			const points = trip.telemetry.slice(event.startIndex, event.endIndex + 1).map((sample) => latLng(sample.position));
			L.polyline(points, { color: deviationColor, weight: 5 }).addTo(overlay);
			L.circleMarker(points[0], { radius: 5, color: deviationColor }).bindTooltip('Начало схода').addTo(overlay);
			L.circleMarker(points[points.length - 1], { radius: 5, color: deviationColor }).bindTooltip('Конец схода').addTo(overlay);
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
		if (fit) fitBounds(plan.getBounds());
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
		drawLive(fit, true);
	}

	function drawLive(fit = false, redraw = false) {
		const selected = trips.get(selection.value);
		if (!selected || !livePanel.open) return;
		if (redraw) drawTrip(selected, fit);
		fleetMarkers.addTo(map);
		for (const trip of trips.values()) {
			const sample = trip.telemetry.at(-1);
			const finished = trip.status === 'completed';
			if (!sample) {
				if (trip.marker) fleetMarkers.removeLayer(trip.marker);
				continue;
			}
			const unavailable = Boolean(trip.gpsUnavailable);
			const color = unavailable ? '#716458' : finished ? (trip.report.passed ? trackColor : deviationColor) : planColor;
			const radius = trip === selected ? 8 : 6;
			const position = latLng(sample.position);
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
		}).addTo(overlay);
		const started = performance.now();
		let index = 0;
		byID('replay').textContent = 'Остановить';
		function animate(now) {
			const elapsed = Math.min(1, (now - started) / 20000);
			const instant = start + duration * elapsed;
			while (index + 1 < samples.length && at(samples[index + 1]) <= instant) index++;
			if (instant - at(samples[index]) <= gapMs) {
				marker.setLatLng(latLng(samples[index].position));
				overlay.addLayer(marker);
			} else {
				overlay.removeLayer(marker);
			}
			if (elapsed < 1) frame = requestAnimationFrame(animate);
			else stopReplay();
		}
		frame = requestAnimationFrame(animate);
	});

	panel.addEventListener('toggle', () => {
		if (panel.open) {
			if (currentTrip) drawTrip(currentTrip);
		} else {
			stopReplay();
			if (!livePanel.open || !selection.value) resetMap();
		}
	});
	livePanel.addEventListener('toggle', () => {
		if (livePanel.open) {
			if (selection.value) {
				drawLive(false, true);
				fitBounds(fleetBounds);
			} else {
				resetMap();
			}
		} else if (!panel.open || !currentTrip) {
			resetMap();
		}
	});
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

	const randomGPS = byID('live-random-gps');
	const gpsSeed = byID('live-gps-seed');
	function syncGPSSeed() {
		byID('live-gps-seed-field').hidden = !randomGPS.checked;
		gpsSeed.disabled = !randomGPS.checked;
	}
	randomGPS.addEventListener('change', syncGPSSeed);
	gpsSeed.addEventListener('input', () => gpsSeed.setCustomValidity(''));
	syncGPSSeed();

	byID('live-form').addEventListener('submit', (event) => {
		event.preventDefault();
		const params = new URLSearchParams({ count: countInput.value, speed: byID('live-speed').value });
		for (const route of byID('live-routes').selectedOptions) params.append('route_id', route.value);
		if (!schedule.disabled) {
			const departures = schedule.value.trim().split(/\r?\n/).map((line) => localDeparture(line.trim()));
			const times = departures.map(Date.parse);
			if (departures.length !== Number(countInput.value) || departures.some((value) => !value) ||
				Math.max(...times) - Math.min(...times) > 86400000) {
				schedule.setCustomValidity('Укажите время выезда для каждого автобуса. Размах расписания — до 24 часов.');
				schedule.reportValidity();
				return;
			}
			for (const departure of departures) params.append('departure', departure);
		} else {
			const start = byID('live-start');
			const departure = localDeparture(start.value);
			if (!departure) {
				byID('live-status').textContent = 'Укажите дату первого выезда с годом от 1 до 9998.';
				return;
			}
			params.set('start_at', departure);
			params.set('start_interval_s', intervalInput.value);
		}
		if (randomGPS.checked) {
			if (BigInt(gpsSeed.value) > 18446744073709551615n) {
				gpsSeed.setCustomValidity('Максимальное значение seed — 18446744073709551615.');
				gpsSeed.reportValidity();
				return;
			}
			params.set('gps_gap_seed', gpsSeed.value);
		}
		startFleet(params);
	});
	byID('live-quick').addEventListener('click', () => startFleet(new URLSearchParams({ speed: '600' })));

	function startFleet(params) {
		byID('live-config').open = false;
		stream?.close();
		trips.clear();
		fleetMarkers.clearLayers();
		fleetBounds = L.latLngBounds([]);
		runId = completedAt = undefined;
		selection.replaceChildren();
		byID('live-result').hidden = true;
		byID('live-export').hidden = true;
		resetMap();
		const status = byID('live-status');
		status.textContent = 'Подключаемся к симуляции…';
		const source = new EventSource('/api/v1/demo/trips/stream?' + params);
		stream = source;
		source.onmessage = ({ data }) => {
			if (stream !== source) return;
			const frame = JSON.parse(data);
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
				status.textContent = 'Симуляция запущена';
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
			if (selectedChanged) showReport(trips.get(selection.value), byID('live-report'));
			byID('live-result').hidden = false;
			drawLive(false, selectedChanged);
			if (frame.plans && livePanel.open) fitBounds(fleetBounds);
			if (frame.done) {
				source.close();
				stream = undefined;
				completedAt = frame.completedAt;
				status.textContent = 'Прогон завершён · ' + localDateTime.format(new Date(completedAt)) + ' (Сургут, время симуляции)';
				byID('live-export').hidden = false;
			}
		};
		source.onerror = () => {
			if (stream !== source) return;
			source.close();
			stream = undefined;
			status.textContent = 'Поток прерван. Запустите новый прогон.';
		};
	}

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
			showReport(trip, byID('report'));
			if (panel.open) drawTrip(trip);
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

	return function setRoutes(routes) {
		const select = byID('route');
		const options = routes.map((route) => new Option('№ ' + route.number + ' · ' + route.name, route.id));
		select.replaceChildren(...options);
		byID('live-routes').replaceChildren(...options.map((option) => new Option(option.text, option.value)));
		byID('run').disabled = !routes.length;
		byID('live-run').disabled = !routes.length;
		byID('live-quick').disabled = !routes.length;
	};
}
