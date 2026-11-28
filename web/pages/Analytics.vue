<script setup>
import { computed, onMounted, onUnmounted, ref, shallowRef } from 'vue';
import TripAnalyticsReport from '../components/TripAnalyticsReport.vue';
import { localDateTime } from '../shared/format.js';
import { buildTripAnalytics, parsePeriod, tripPeriod } from '../shared/trip-analytics.js';
import './analytics.css';

const base = '/api/v1/simulation/trips';
const trips = shallowRef([]);
const result = shallowRef(null);
const routeId = ref('');
const tripId = ref('');
const from = ref('');
const to = ref('');
const useLatestEnd = ref(true);
const loading = ref('');
const error = ref('');
const periodError = ref('');
const thresholdM = ref('');
const thresholdError = ref('');
const minThresholdM = 10;
const maxThresholdM = 1000;
let request;

const routes = computed(() => [...new Map(trips.value.map((trip) => [trip.routeId, trip.routeNumber]))]
	.sort((a, b) => a[1].localeCompare(b[1], 'ru', { numeric: true })));
const routeTrips = computed(() => trips.value.filter((trip) => trip.routeId === routeId.value));
const selectedTrip = computed(() => routeTrips.value.find((trip) => trip.id === tripId.value));

async function load(url, label, onSuccess, onMissing) {
	request?.abort();
	const controller = new AbortController();
	request = controller;
	error.value = '';
	loading.value = label;
	try {
		const response = await fetch(url, { signal: controller.signal });
		if (response.status === 404 && onMissing && request === controller) {
			onMissing();
			return;
		}
		if (!response.ok) throw new Error();
		const data = await response.json();
		if (request === controller) onSuccess(data);
	} catch {
		if (request === controller) error.value = 'Не удалось загрузить ' + label + '.';
	} finally {
		if (request === controller) loading.value = '';
	}
}

function loadTrips() {
	load(base, 'рейсы симуляции', (data) => {
		trips.value = data.trips;
		if (!routes.value.some(([id]) => id === routeId.value)) routeId.value = routes.value[0]?.[0] ?? '';
		if (!selectedTrip.value) selectRoute();
	});
}

function selectRoute() {
	tripId.value = '';
	selectTrip();
}

function selectTrip() {
	result.value = null;
	periodError.value = '';
	error.value = '';
	const period = selectedTrip.value && tripPeriod(selectedTrip.value);
	from.value = period?.from ?? '';
	to.value = period?.to ?? '';
	useLatestEnd.value = true;
}

function isValidThreshold(value) {
	return value === '' || (value >= minThresholdM && value <= maxThresholdM);
}

function tripUrl() {
	const url = base + '/' + encodeURIComponent(tripId.value);
	return thresholdM.value === '' ? url : url + '?thresholdM=' + thresholdM.value;
}

function generate() {
	if (!isValidThreshold(thresholdM.value)) {
		thresholdError.value = 'Допуск от маршрута - от ' + minThresholdM + ' до ' + maxThresholdM + ' м.';
		return;
	}
	thresholdError.value = '';
	const period = parsePeriod(from.value, to.value);
	if (!period && !useLatestEnd.value) {
		periodError.value = 'Конец периода должен быть не раньше начала.';
		return;
	}
	periodError.value = '';
	load(tripUrl(), 'данные рейса', (trip) => {
		if (useLatestEnd.value) to.value = tripPeriod(trip).to;
		const updatedPeriod = parsePeriod(from.value, to.value);
		if (!updatedPeriod) {
			periodError.value = 'Конец периода должен быть не раньше начала.';
			return;
		}
		result.value = buildTripAnalytics(trip, updatedPeriod);
	}, () => {
		error.value = 'Рейс больше недоступен. Обновите список рейсов.';
	});
}

onMounted(loadTrips);
onUnmounted(() => {
	request?.abort();
	request = null;
});
</script>

<template>
	<div class="analytics-page">
		<header class="page-heading">
			<h1>Аналитика</h1>
		</header>

		<section class="card" aria-labelledby="analytics-filters">
			<div class="analytics-report-heading">
				<h2 id="analytics-filters">Рейсы симуляции</h2>
				<ElButton size="small" :disabled="!!loading" @click="loadTrips">Обновить список</ElButton>
			</div>
			<p class="analytics-note">Данные поступают из симуляции на карте. Время указано по Сургуту (UTC+5).</p>
			<p v-if="!trips.length && !loading && !error" role="status">В симуляции пока нет рейсов.</p>
			<form v-if="trips.length" class="analytics-form" @submit.prevent="generate">
				<label>
					Маршрут
					<select v-model="routeId" :disabled="!!loading" @change="selectRoute">
						<option v-for="[id, number] in routes" :key="id" :value="id">{{ number }}</option>
					</select>
				</label>
				<label>
					Рейс
					<select v-model="tripId" :disabled="!!loading" @change="selectTrip">
						<option value="" disabled>Выберите рейс</option>
						<option v-for="item in routeTrips" :key="item.id" :value="item.id">
							{{ item.plate }} · {{ localDateTime.format(new Date(item.startedAt)) }} ·
							{{ item.finishedAt ? 'завершён' : 'в пути' }}{{ item.partial ? ' (фрагмент)' : '' }}
						</option>
					</select>
				</label>
				<label>
					Начало периода
					<input v-model="from" type="datetime-local" step="1" required :disabled="!selectedTrip || !!loading" @input="periodError = ''">
				</label>
				<label>
					Конец периода
					<input v-model="to" type="datetime-local" step="1" required :disabled="!selectedTrip || !!loading"
						@input="periodError = ''; useLatestEnd = false">
				</label>
				<label>
					Допуск от маршрута, м
					<input v-model.number="thresholdM" type="number" :min="minThresholdM" :max="maxThresholdM" step="1"
						placeholder="как на сервере" :disabled="!selectedTrip || !!loading" @input="thresholdError = ''">
				</label>
				<ElButton type="primary" native-type="submit" :disabled="!selectedTrip || !!loading">Сформировать отчёт</ElButton>
			</form>
			<p v-if="loading" role="status">Загружаем {{ loading }}…</p>
			<p v-if="error || periodError || thresholdError" role="alert">{{ error || periodError || thresholdError }}</p>
		</section>

		<TripAnalyticsReport v-if="result" :result="result" />
	</div>
</template>
