import AssessmentMap from '../components/AssessmentMap.js';
import FleetForm from '../components/FleetForm.js';
import TripReport from '../components/TripReport.js';
import { clock, localDateTime, tripStatuses } from '../shared/format.js';
import { useTrackMatch } from '../shared/track-match.js';

const { computed, onMounted, onUnmounted, ref, shallowRef, watch } = Vue;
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

export default {
	components: { AssessmentMap, FleetForm, TripReport },
	props: { runId: String },
	setup(props) {
		const archive = shallowRef(null);
		const archiveError = ref('');
		const archiveStatus = ref('');
		const archiveSelection = ref('');
		const showConfiguration = ref(!running.value && !complete.value);
		const cancelControl = ref();
		const settingsSummary = ref();
		const focusPoint = shallowRef(null);
		const isArchive = computed(() => Boolean(props.runId));
		let archiveRequest;

		watch(() => props.runId, async (id) => {
			archiveRequest?.abort();
			archive.value = null;
			archiveSelection.value = '';
			archiveError.value = '';
			if (!id) return;
			const active = new AbortController();
			archiveRequest = active;
			archiveStatus.value = 'Открываем прогон…';
			try {
				const response = await fetch(demoAPI + '/runs/' + encodeURIComponent(id), { signal: active.signal });
				if (response.status === 404) throw new Error('Сохранённый прогон не найден.');
				if (!response.ok) throw new Error('HTTP ' + response.status);
				const result = await response.json();
				if (active.signal.aborted) return;
				archive.value = {
					...result,
					trips: result.trips.map(({ plan, samples, ...trip }) =>
						({ ...plan, ...trip, telemetry: samples, status: 'completed' })),
				};
				archiveSelection.value = archive.value.trips[0]?.id ?? '';
				archiveStatus.value = finishText(result.simulationFinishedAt);
			} catch (error) {
				if (!active.signal.aborted) {
					archiveError.value = error.message;
					archiveStatus.value = '';
				}
			}
		}, { immediate: true });

		onMounted(() => { if (!isArchive.value) void loadRoutes(); });
		onUnmounted(() => archiveRequest?.abort());

		const fleetTrips = computed(() => isArchive.value ? archive.value?.trips ?? [] : liveTrips.value);
		const selection = computed({
			get: () => isArchive.value ? archiveSelection.value : liveSelection.value,
			set: (id) => {
				if (isArchive.value) archiveSelection.value = id;
				else liveSelection.value = id;
			},
		});
		const selectedTrip = computed(() => fleetTrips.value.find((trip) => trip.id === selection.value) ?? null);
		const activeRunId = computed(() => isArchive.value ? archive.value?.id : liveRunId.value);
		const resultAvailable = computed(() => isArchive.value ? Boolean(archive.value) : complete.value);
		const status = computed(() => isArchive.value ? archiveStatus.value : liveStatus.value);
		const selectedClock = computed(() => isArchive.value ? archive.value?.simulationFinishedAt : fleetClock.value);
		const signalTime = computed(() => {
			if (!isArchive.value) return liveSignalTime.value;
			return fleetTrips.value.some((trip) => trip.report?.signalWait) ? selectedClock.value : undefined;
		});
		const downloadURL = computed(() => resultAvailable.value ? demoAPI + '/runs/' + encodeURIComponent(activeRunId.value) + '/export?format=' : '');
		const progress = computed(() => {
			const totals = { waiting: 0, running: 0, completed: 0, passed: 0, gpsUnavailable: 0 };
			for (const trip of fleetTrips.value) {
				totals[trip.status]++;
				if (trip.status === 'completed' && trip.report?.passed) totals.passed++;
				if (trip.gpsUnavailable) totals.gpsUnavailable++;
			}
			return totals;
		});
		const { matched, matchStatus, matchVisible, matchBusy, toggleMatch } = useTrackMatch(selectedTrip,
			() => resultAvailable.value ? activeRunId.value : undefined);
		watch(selection, () => { focusPoint.value = null; });

		async function launch(options) {
			showConfiguration.value = false;
			void startRun(options);
			await Vue.nextTick();
			cancelControl.value?.focus();
		}

		function stop() {
			cancelRun();
			settingsSummary.value?.focus();
		}

		function focus(point) {
			focusPoint.value = { ...point };
		}

		function selectTrip(id) {
			selection.value = id;
		}

		function tripLabel(trip) {
			const status = trip.gpsUnavailable ? 'GPS недоступен' :
				trip.status === 'completed' ? (trip.report?.passed ? 'Зачёт' : 'Незачёт') : tripStatuses[trip.status];
			return '№ ' + trip.routeNumber + ' · автобус ' + trip.vehicleId.slice(-3) + ' · ' + status;
		}

		return { isArchive, archiveError, activeRunId, status, routes, routeError, loadRoutes, showConfiguration,
			cancelControl, settingsSummary, running, resultAvailable, fleetTrips, selection, selectedTrip, selectTrip,
			focus, focusPoint, progress, signalTime, matched, matchStatus, matchVisible, matchBusy, toggleMatch,
			clock: computed(() => clock(selectedClock.value)),
			launch, stop, quick: () => launch({ params: new URLSearchParams({ speed: '600' }) }), tripLabel, downloadURL };
	},
	template: `
		<section class="fleet-page">
			<header class="page-heading">
				<div>
					<h1>{{ isArchive ? 'Отчёт по прогону' : 'Потоковая проверка рейсов' }}</h1>
					<p v-if="activeRunId && isArchive" id="trip-live-id">Прогон {{ activeRunId }}</p>
				</div>
				<RouterLink v-if="isArchive" class="link-btn" :to="{ name: 'history' }">Все прогоны</RouterLink>
			</header>
			<div class="workspace">
				<AssessmentMap :trip="selectedTrip?.report ? selectedTrip : null" :trips="fleetTrips"
					:simulation-at="signalTime" :focus="focusPoint" :match="matched" @select="selectTrip"/>
				<aside class="workspace-sidebar trip">
					<section v-if="!isArchive" class="card">
						<button id="trip-live-quick" class="trip__run" type="button" :disabled="!routes.length" @click="quick">Быстрый прогон · 3 рейса</button>
						<details id="trip-live-config" class="trip__config" :open="showConfiguration" @toggle="showConfiguration = $event.target.open">
							<summary ref="settingsSummary">Параметры прогона</summary>
							<p v-if="routeError" role="alert">{{ routeError }} <button class="link-btn" type="button" @click="loadRoutes">Повторить</button></p>
							<FleetForm :routes="routes" :running="running" @start="launch"/>
						</details>
						<button v-if="running" id="trip-live-cancel" ref="cancelControl" class="link-btn" type="button" @click="stop">Остановить прогон</button>
					</section>
					<p v-if="archiveError" role="alert">{{ archiveError }}</p>
					<p v-if="status" id="trip-live-status" role="status">{{ status }}</p>
					<section v-if="fleetTrips.length" id="trip-live-result" class="card">
						<h2 v-if="!isArchive">Результаты прогона</h2>
						<p v-if="activeRunId && !isArchive" id="trip-live-id">Прогон {{ activeRunId }}</p>
						<progress id="trip-live-bar" :max="fleetTrips.length" :value="progress.completed" aria-label="Завершённые рейсы"></progress>
						<p id="trip-live-progress">{{ clock }} · завершено {{ progress.completed }}/{{ fleetTrips.length }} · в пути {{ progress.running }} · ожидают {{ progress.waiting }}</p>
						<p>Зачёт {{ progress.passed }} · незачёт {{ progress.completed - progress.passed }}<template v-if="progress.gpsUnavailable"> · GPS недоступен {{ progress.gpsUnavailable }}</template></p>
						<div v-if="downloadURL" class="trip__actions">
							<a id="trip-live-export" :href="downloadURL + 'json'" download>Скачать JSON</a>
							<a :href="downloadURL + 'csv'" download>Скачать CSV</a>
						</div>
						<label>Рейс <select id="trip-live-selection" v-model="selection">
							<option v-for="trip in fleetTrips" :key="trip.id" :value="trip.id">{{ tripLabel(trip) }}</option>
						</select></label>
						<div class="trip__actions">
							<button id="trip-live-match" class="link-btn" type="button" :disabled="matchBusy || selectedTrip?.status !== 'completed' || selectedTrip.telemetry.length < 2"
								:aria-pressed="String(matchVisible)" @click="toggleMatch">{{ matchVisible ? 'Скрыть трек по дорогам' : 'Показать трек по дорогам' }}</button>
						</div>
						<p v-if="matchStatus" id="trip-live-match-status" role="status">{{ matchStatus }}</p>
						<TripReport v-if="selectedTrip?.report" id="trip-live-report" :trip="selectedTrip" @focus="focus"/>
					</section>
				</aside>
			</div>
		</section>
	`,
};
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
