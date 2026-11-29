<script setup>
import { computed, onMounted, onUnmounted, ref, shallowRef } from 'vue';
import { ElConfigProvider, ElDatePicker, ElOption, ElSelect } from 'element-plus';
import ru from 'element-plus/es/locale/lang/ru.mjs';
import 'element-plus/es/components/select/style/css';
import 'element-plus/es/components/option/style/css';
import 'element-plus/es/components/date-picker/style/css';
import TripAnalyticsReport from '../components/TripAnalyticsReport.vue';
import { useMobile } from '../shared/mobile.js';
import { buildTripAnalytics, parsePeriod, tripPeriod } from '../shared/trip-analytics.js';
import { numberedTrips, routeVehicles, tripDay, vehicleDays } from '../shared/trip-picker.js';
import './analytics.css';

const base = '/api/v1/simulation/trips';
const trips = shallowRef([]);
const generated = shallowRef(null);
const isMobile = useMobile();
const routeId = ref('');
const vehicleId = ref('');
const day = ref('');
const tripId = ref('');
const from = ref('');
const to = ref('');
const useLatestEnd = ref(true);
const period = computed({
	get: () => [from.value, to.value],
	set: (value) => {
		const [start, end] = value ?? ['', ''];
		if (end !== to.value) useLatestEnd.value = false;
		from.value = start;
		to.value = end;
		periodError.value = '';
	},
});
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
const vehicles = computed(() => routeVehicles(routeTrips.value));
const vehicleTrips = computed(() => routeTrips.value.filter((trip) => trip.vehicleId === vehicleId.value));
const days = computed(() => vehicleDays(vehicleTrips.value));
const dayTrips = computed(() => numberedTrips(vehicleTrips.value.filter((trip) => tripDay(trip) === day.value)));
const selectedTrip = computed(() => dayTrips.value.find((trip) => trip.id === tripId.value));
const reportStale = computed(() => {
	const filters = generated.value?.filters;
	return !!filters && (from.value !== filters.from || to.value !== filters.to || thresholdM.value !== filters.thresholdM);
});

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
		keepSelection();
	});
}

function keepSelection() {
	if (!vehicles.value.some(({ id }) => id === vehicleId.value)) selectRoute();
	else if (!days.value.some(({ id }) => id === day.value)) selectVehicle();
	else if (!selectedTrip.value) selectDay();
}

function selectRoute() {
	vehicleId.value = vehicles.value[0]?.id ?? '';
	selectVehicle();
}

function selectVehicle() {
	day.value = days.value[0]?.id ?? '';
	selectDay();
}

function selectDay() {
	tripId.value = dayTrips.value.at(-1)?.id ?? '';
	selectTrip();
}

function selectTrip() {
	generated.value = null;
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
	const filters = { from: from.value, to: to.value, thresholdM: thresholdM.value };
	const latest = useLatestEnd.value;
	const url = base + '/' + encodeURIComponent(tripId.value) +
		(filters.thresholdM === '' ? '' : '?thresholdM=' + filters.thresholdM);
	load(url, 'данные рейса', (trip) => {
		if (latest) filters.to = tripPeriod(trip).to;
		const updatedPeriod = parsePeriod(filters.from, filters.to);
		if (!updatedPeriod) {
			periodError.value = 'Конец периода должен быть не раньше начала.';
			return;
		}
		if (latest) to.value = filters.to;
		generated.value = { filters, result: buildTripAnalytics(trip, updatedPeriod) };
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
			<ElConfigProvider :locale="ru">
				<form v-if="trips.length" class="analytics-form" @submit.prevent="generate">
					<div class="analytics-field">
						<label for="analytics-route">Маршрут</label>
						<ElSelect id="analytics-route" v-model="routeId" filterable :disabled="!!loading"
							no-match-text="Нет такого маршрута" @change="selectRoute">
							<ElOption v-for="[id, number] in routes" :key="id" :value="id" :label="number" />
						</ElSelect>
					</div>
					<div class="analytics-field">
						<label for="analytics-vehicle">Машина</label>
						<ElSelect id="analytics-vehicle" v-model="vehicleId" filterable :disabled="!!loading"
							no-match-text="Нет такой машины" @change="selectVehicle">
							<ElOption v-for="item in vehicles" :key="item.id" :value="item.id" :label="item.plate" />
						</ElSelect>
					</div>
					<div class="analytics-field">
						<label for="analytics-day">Дата</label>
						<ElSelect id="analytics-day" v-model="day" :disabled="!!loading" @change="selectDay">
							<ElOption v-for="item in days" :key="item.id" :value="item.id" :label="item.label" />
						</ElSelect>
					</div>
					<div class="analytics-field analytics-field--wide">
						<label for="analytics-trip">Рейс и время</label>
						<ElSelect id="analytics-trip" v-model="tripId" :disabled="!!loading" @change="selectTrip">
							<ElOption v-for="item in dayTrips" :key="item.id" :value="item.id" :label="item.label" />
						</ElSelect>
					</div>
					<div class="analytics-field analytics-field--wide">
						<span id="analytics-period">Период</span>
						<ElDatePicker v-model="period" type="datetimerange" value-format="YYYY-MM-DDTHH:mm:ss"
							format="DD.MM.YYYY HH:mm:ss" range-separator="-" start-placeholder="Начало" end-placeholder="Конец"
							:single-panel="isMobile" popper-class="analytics-period-popper"
							:clearable="false" aria-labelledby="analytics-period" :disabled="!selectedTrip || !!loading" />
					</div>
					<label>
						Допуск от маршрута, м
						<input v-model.number="thresholdM" type="number" :min="minThresholdM" :max="maxThresholdM" step="1"
							placeholder="как на сервере" :disabled="!selectedTrip || !!loading" @input="thresholdError = ''">
					</label>
					<ElButton type="primary" native-type="submit" :disabled="!selectedTrip || !!loading">Сформировать отчёт</ElButton>
				</form>
			</ElConfigProvider>
			<p v-if="loading" role="status">Загружаем {{ loading }}…</p>
			<p v-if="error || periodError || thresholdError" role="alert">{{ error || periodError || thresholdError }}</p>
		</section>

		<TripAnalyticsReport v-if="generated" :result="generated.result" :stale="reportStale" :loading="!!loading" />
	</div>
</template>
