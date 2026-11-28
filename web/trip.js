function attachTripDemo(map, liveLayers) {
	'use strict';

	const byID = (id) => document.getElementById('trip-' + id);
	const panel = document.getElementById('trip');
	const overlay = L.layerGroup().addTo(map);
	const timeFormat = new Intl.DateTimeFormat('ru-RU', {
		timeZone: 'Asia/Yekaterinburg', hour: '2-digit', minute: '2-digit', second: '2-digit',
	});
	const clock = (at) => at ? timeFormat.format(new Date(at)) : '—';
	const latLng = (point) => [point.lat, point.lon];
	const at = (sample) => Date.parse(sample.at);
	const planColor = '#1565c0';
	const trackColor = '#087e69';
	const deviationColor = '#c6253b';
	const gapMs = 15000;
	const stopStatuses = { on_time: 'Вовремя', late: 'Опоздание', early: 'Опережение', missed: 'Пропуск' };
	const eventNames = {
		late_start: 'Поздний выезд', deviation: 'Сход с маршрута', gps_spike: 'Выброс GPS', gps_gap: 'Пропадание GPS',
	};
	let frame = 0;
	let request = 0;
	let currentTrip;

	function node(tag, value, parent) {
		const element = document.createElement(tag);
		element.textContent = value;
		if (parent) parent.appendChild(element);
		return element;
	}

	function showReport(trip) {
		const report = trip.report;
		const box = byID('report');
		box.replaceChildren();
		const verdict = node('h2', report.passed ? 'Зачёт' : 'Незачёт', box);
		verdict.className = report.passed ? 'trip__pass' : 'trip__fail';
		node('p', 'Рейс ' + trip.id + ' · автобус ' + trip.vehicleId, box);
		const percent = Math.round(report.visited / report.stops.length * 100);
		node('p', 'Остановки ' + report.visited + '/' + report.stops.length + ' (' + percent + '%) · сходы ' + report.deviations.length, box);
		const problems = report.stops.filter((stop) => stop.status !== 'on_time').length;
		const reasons = [];
		if (report.deviations.length) reasons.push('обнаружены сходы с маршрута');
		if (problems) reasons.push('нарушения на остановках — ' + problems);
		node('p', reasons.length ? reasons.join(', ') : 'Все остановки пройдены вовремя. Сходов нет.', box);
		const events = node('ul', '', box);
		for (const event of report.deviations) {
			const start = trip.telemetry[event.startIndex];
			const end = trip.telemetry[event.endIndex];
			const item = node('li', '', events);
			const label = clock(start.at) + '–' + clock(end.at) + ' · ' + event.durationSeconds + ' с · ' +
				Math.round(event.maxDistanceM) + ' м' + (event.street ? ' · ' + event.street : '');
			const button = node('button', label, item);
			button.type = 'button';
			button.className = 'link-btn';
			button.addEventListener('click', () => map.setView(latLng(start.position), 15));
		}

		const stops = node('details', '', box);
		node('summary', 'График остановок', stops);
		node('p', 'Допуск −' + report.earlySeconds + ' / +' + report.lateSeconds + ' с', stops);
		const list = node('ul', '', stops);
		for (const stop of report.stops) {
			const delta = stop.actual && stop.deltaSeconds
				? ' (' + (stop.deltaSeconds > 0 ? '+' : '') + stop.deltaSeconds + ' с)' : '';
			node('li', stop.name + ' · ' + clock(stop.planned) + ' → ' + clock(stop.actual) +
				delta + ' · ' + stopStatuses[stop.status], list);
		}

		if (trip.injected.length) {
			const truth = node('details', '', box);
			node('summary', 'Заложенные события', truth);
			const labels = node('ul', '', truth);
			for (const event of trip.injected) {
				const range = event.from === event.to ? clock(event.from) : clock(event.from) + '–' + clock(event.to);
				node('li', eventNames[event.kind] + ' · ' + range, labels);
			}
		}
	}

	function drawTrip(trip) {
		overlay.clearLayers();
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
		}
		map.fitBounds(plan.getBounds(), {
			paddingTopLeft: [window.innerWidth > 640 ? 350 : 20, 20],
			paddingBottomRight: [20, window.innerWidth > 640 ? 20 : window.innerHeight * 0.55],
		});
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
			overlay.clearLayers();
			for (const layer of liveLayers) layer.addTo(map);
		}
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
			showReport(trip);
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
		select.replaceChildren(...routes.map((route) => new Option('№ ' + route.number + ' · ' + route.name, route.id)));
		byID('run').disabled = !routes.length;
	};
}
