import { ref, shallowRef } from 'vue';
import { localDateTime } from './format.js';

const demoAPI = '/api/v1/demo';

// Keep an open stream and its accumulated coordinates when switching pages.
const liveTrips = shallowRef([]);
const liveSelection = ref('');
const liveRunId = ref('');
const liveStatus = ref('');
const running = ref(false);
const complete = ref(false);
const fleetClock = ref('');
const liveSignalTime = ref('');
const routes = shallowRef([]);
const routeError = ref('');
let controller;
let routeRequest;

async function loadRoutes() {
	if (routes.value.length || routeRequest) return;
	routeError.value = '';
	routeRequest = (async () => {
		const response = await fetch('/api/v1/routes');
		if (!response.ok) throw new Error('HTTP ' + response.status);
		routes.value = (await response.json()).routes ?? [];
	})();
	try {
		await routeRequest;
	} catch (error) {
		routeError.value = 'Не удалось загрузить маршруты · ' + error.message;
	} finally {
		routeRequest = undefined;
	}
}

function finishText(time) {
	return 'Прогон завершён · ' + localDateTime.format(new Date(time)) + ' (Сургут, время симуляции)';
}

function applyFrame(frame) {
	const updates = new Map((frame.updates ?? []).map((entry) => [entry.id, entry]));
	let trips = liveTrips.value;
	if (frame.plans) {
		liveRunId.value = frame.runId;
		trips = frame.plans.map((plan) => ({ ...plan, telemetry: [], status: 'waiting' }));
		liveSelection.value = trips[0]?.id ?? '';
		liveStatus.value = 'Симуляция запущена';
	}
	liveTrips.value = trips.map((trip) => {
		const update = updates.get(trip.id);
		if (!update) return trip;
		const { samples, ...status } = update;
		if (samples) trip.telemetry.push(...samples);
		return { ...trip, ...status };
	});
	fleetClock.value = frame.at;
}

function cancelRun() {
	if (!controller) return;
	const active = controller;
	controller = undefined;
	active.abort();
	running.value = false;
	liveStatus.value = 'Прогон остановлен.';
}

async function startRun({ options = {}, params, useTrafficSignals = false } = {}) {
	controller?.abort();
	const active = new AbortController();
	controller = active;
	running.value = true;
	complete.value = false;
	liveTrips.value = [];
	liveRunId.value = '';
	liveSelection.value = '';
	fleetClock.value = '';
	liveSignalTime.value = '';
	liveStatus.value = 'Подключаемся к симуляции…';
	try {
		const url = demoAPI + '/trips/stream' + (params ? '?' + params : '');
		const response = await fetch(url, { ...options, signal: active.signal });
		if (!response.ok) {
			const message = (await response.text()).trim();
			throw new Error('HTTP ' + response.status + (message ? ' · ' + message : ''));
		}
		if (!response.body || response.headers.get('Content-Type')?.split(';')[0].trim().toLowerCase() !== 'text/event-stream') {
			throw new Error('Сервер не открыл поток симуляции.');
		}
		for await (const data of readFleetEventsStream(response.body)) {
			if (controller !== active) return;
			const frame = JSON.parse(data);
			applyFrame(frame);
			if (useTrafficSignals) liveSignalTime.value = frame.completedAt ?? frame.at;
			if (frame.done) {
				complete.value = true;
				liveStatus.value = finishText(frame.completedAt ?? frame.at);
				return;
			}
		}
		throw new Error('Поток завершился до получения итога. Запустите новый прогон.');
	} catch (error) {
		if (controller === active) liveStatus.value = 'Ошибка прогона · ' + error.message;
	} finally {
		if (controller === active) {
			controller = undefined;
			running.value = false;
		}
	}
}

export async function* readFleetEventsStream(body) {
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

export {
	cancelRun, startRun, loadRoutes, finishText, demoAPI,
	liveTrips, liveSelection, liveRunId, liveStatus, running, complete, fleetClock, liveSignalTime, routes, routeError,
};
