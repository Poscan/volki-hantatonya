<script setup>
import AssessmentMap from '../components/AssessmentMap.vue';
import FleetForm from '../components/FleetForm.vue';
import TripReport from '../components/TripReport.vue';
import { clock, tripStatuses } from '../shared/format.js';
import { useTrackMatch } from '../shared/track-match.js';

import { computed, nextTick, onMounted, onUnmounted, ref, shallowRef, watch } from 'vue';
import {
	cancelRun, startRun, loadRoutes, finishText, demoAPI, liveTrips, liveSelection, liveRunId,
	liveStatus, running, complete, fleetClock, liveSignalTime, routes, routeError,
} from '../shared/fleet-run.js';

const props = defineProps({ runId: String });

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
	await nextTick();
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

const fleetClockLabel = computed(() => clock(selectedClock.value));
const quick = () => launch({ params: new URLSearchParams({ speed: '600' }) });
</script>

<template>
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
					<ElButton type="primary" size="small" id="trip-live-quick" native-type="button" :disabled="!routes.length" @click="quick">Быстрый прогон · 3 рейса</ElButton>
					<details id="trip-live-config" class="trip__config" :open="showConfiguration" @toggle="showConfiguration = $event.target.open">
						<summary ref="settingsSummary">Параметры прогона</summary>
						<p v-if="routeError" role="alert">{{ routeError }} <ElButton link type="primary" size="small" native-type="button" @click="loadRoutes">Повторить</ElButton></p>
						<FleetForm :routes="routes" :running="running" @start="launch"/>
					</details>
					<button v-if="running" id="trip-live-cancel" ref="cancelControl" class="link-btn" type="button" @click="stop">Остановить прогон</button>
				</section>
				<ElAlert v-if="archiveError" type="error" :title="archiveError" :closable="false" show-icon />
				<p v-if="status" id="trip-live-status" role="status">{{ status }}</p>
				<section v-if="fleetTrips.length" id="trip-live-result" class="card">
					<h2 v-if="!isArchive">Результаты прогона</h2>
					<p v-if="activeRunId && !isArchive" id="trip-live-id">Прогон {{ activeRunId }}</p>
					<progress id="trip-live-bar" :max="fleetTrips.length" :value="progress.completed" aria-label="Завершённые рейсы"></progress>
					<p id="trip-live-progress">{{ fleetClockLabel }} · завершено {{ progress.completed }}/{{ fleetTrips.length }} · в пути {{ progress.running }} · ожидают {{ progress.waiting }}</p>
					<p>Зачёт {{ progress.passed }} · незачёт {{ progress.completed - progress.passed }}<template v-if="progress.gpsUnavailable"> · GPS недоступен {{ progress.gpsUnavailable }}</template></p>
					<div v-if="downloadURL" class="trip__actions">
						<a id="trip-live-export" :href="downloadURL + 'json'" download>Скачать JSON</a>
						<a :href="downloadURL + 'csv'" download>Скачать CSV</a>
					</div>
					<label>Рейс <select id="trip-live-selection" v-model="selection">
						<option v-for="trip in fleetTrips" :key="trip.id" :value="trip.id">{{ tripLabel(trip) }}</option>
					</select></label>
					<div class="trip__actions">
						<ElButton link type="primary" size="small" id="trip-live-match" native-type="button" :disabled="matchBusy || selectedTrip?.status !== 'completed' || selectedTrip.telemetry.length < 2"
							:aria-pressed="String(matchVisible)" @click="toggleMatch">{{ matchVisible ? 'Скрыть трек по дорогам' : 'Показать трек по дорогам' }}</ElButton>
					</div>
					<p v-if="matchStatus" id="trip-live-match-status" role="status">{{ matchStatus }}</p>
					<TripReport v-if="selectedTrip?.report" id="trip-live-report" :trip="selectedTrip" @focus="focus"/>
				</section>
			</aside>
		</div>
	</section>
</template>
