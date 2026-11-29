<script setup>
import { computed } from 'vue';
import TripAnalyticsCharts from './TripAnalyticsCharts.vue';
import TripAnalyticsMap from './TripAnalyticsMap.vue';
import StatusBadge from './StatusBadge.vue';
import { checkBadge, stopBadge } from '../shared/status-badges.js';
import { plannedEventMatchMarginSeconds } from '../shared/planned-events.js';
import { tripAnalyticsExport } from '../shared/trip-analytics.js';
import { durationText, kilometers, localDateTime, problemLabels, seconds, wholeMeters } from '../shared/format.js';

const props = defineProps({
	result: { type: Object, required: true },
	stale: Boolean,
	loading: Boolean,
});
const trip = computed(() => props.result.trip);
const report = computed(() => trip.value.report);
const hasVerdict = computed(() => Boolean(trip.value.finishedAt) && !trip.value.partial);
const status = computed(() => {
	if (!trip.value.finishedAt) return 'В пути';
	if (trip.value.partial) return 'Фрагмент рейса';
	return report.value.passed ? 'Зачёт' : 'Незачёт';
});
const date = (at) => at == null ? '—' : localDateTime.format(new Date(at));
const percentFormat = new Intl.NumberFormat('ru-RU', { style: 'percent', maximumFractionDigits: 2 });
const percent = (visited, count) => count ? percentFormat.format(visited / count) : '—';
const metersInKilometer = 1000;
const routeKilometer = (position) => position ? kilometers.format(position.distanceM / metersInKilometer) : '?';
const routeSection = (event) => event.leftRoute || event.returnedToRoute
	? routeKilometer(event.leftRoute) + ' - ' + routeKilometer(event.returnedToRoute)
	: '-';
const delta = (value) => (value > 0 ? '+' : '') + seconds.format(value) + ' с';

const checks = computed(() => props.result.plannedEventChecks);
const problems = computed(() => (trip.value.problems ?? []).map((problem) => problemLabels[problem] ?? problem).join(', '));

const gapReason = computed(() => {
	const gaps = report.value.gaps ?? [];
	if (!gaps.length) return null;
	const longest = Math.max(...gaps.map((gap) => (Date.parse(gap.to) - Date.parse(gap.from)) / 1000));
	return 'Разрывов GPS - ' + gaps.length + ', самый длинный ' + durationText(longest) +
		'. Сход во время разрыва не проверить.';
});

const reasons = computed(() => {
	const items = verdictReasons.value;
	return gapReason.value ? [...items, gapReason.value] : items;
});

const verdictReasons = computed(() => {
	const { earlyCount, lateCount, deviations, totalStops } = props.result;
	const { passed, visited, thresholdM, minDeviationSeconds, earlySeconds, lateSeconds, minStopFraction } = report.value;
	if (passed) {
		return [
			'Подтверждённых сходов с маршрута нет.',
			'Фактические прибытия уложились в допуски расписания.',
			'Достигнут минимум по посещённым остановкам (' + percentFormat.format(minStopFraction) + ').',
		];
	}
	const items = [];
	if (!trip.value.firstObservedAt) items.push('Нет фактических GPS-данных.');
	if (!totalStops) items.push('В плане нет контрольных остановок.');
	if (deviations.length) {
		items.push('Количество подтверждённых сходов — ' + deviations.length + '. Допуск от маршрута ' +
			wholeMeters.format(thresholdM) + ' м, минимальная длительность схода ' + seconds.format(minDeviationSeconds) + ' с.');
	}
	if (earlyCount) items.push('Прибытия раньше допуска в ' + seconds.format(earlySeconds) + ' с — ' + earlyCount + '.');
	if (lateCount) items.push('Прибытия позже допуска в ' + seconds.format(lateSeconds) + ' с — ' + lateCount + '.');
	if (totalStops && visited / totalStops < minStopFraction) {
		items.push('Посещено ' + percent(visited, totalStops) + ' остановок при минимуме ' + percentFormat.format(minStopFraction) + '.');
	}
	return items.length ? items : ['Симуляция зафиксировала незачёт без указания причины.'];
});

const pendingReason = computed(() => trip.value.partial
	? 'Автобус уже был на маршруте при старте симуляции. Отчёт охватывает наблюдаемый фрагмент.'
	: 'Итоговый вердикт появится после завершения рейса.');

function downloadReport() {
	if (props.stale || props.loading) return;
	const data = tripAnalyticsExport(props.result, {
		passed: hasVerdict.value ? report.value.passed : null,
		status: status.value,
		reasons: hasVerdict.value ? reasons.value : [pendingReason.value],
	});
	const blob = new Blob([JSON.stringify(data, null, 2) + '\n'], { type: 'application/json' });
	const url = URL.createObjectURL(blob);
	const link = document.createElement('a');
	link.href = url;
	link.download = 'trip-' + trip.value.id + '.json';
	document.body.append(link);
	link.click();
	link.remove();
	window.setTimeout(() => URL.revokeObjectURL(url), 1000);
}
</script>

<template>
	<section class="card analytics-report" aria-labelledby="analytics-report-title">
		<div class="analytics-report-heading">
			<div>
				<h2 id="analytics-report-title">Рейс {{ trip.id }}</h2>
				<p>Автобус <strong>{{ trip.vehicleId }}</strong> ({{ trip.plate }}) · маршрут <strong>{{ trip.routeNumber }}</strong></p>
				<p v-if="problems">Заложено генератором: <strong>{{ problems }}</strong></p>
			</div>
			<div class="analytics-report-actions">
				<ElTag :type="hasVerdict ? (report.passed ? 'success' : 'danger') : 'info'">{{ status }}</ElTag>
				<ElButton size="small" native-type="button" :disabled="stale || loading" @click="downloadReport">Скачать отчёт (JSON)</ElButton>
			</div>
		</div>
		<p v-if="stale" role="status">Отчёт построен по предыдущим значениям. Сформируйте отчёт заново, чтобы скачать JSON.</p>
		<p class="analytics-note">Период {{ date(result.start) }} — {{ date(result.end) }} (UTC+5)</p>

		<TripAnalyticsMap :trip="trip" />

		<TripAnalyticsCharts :result="result" />

		<h3>План и факт по рейсу</h3>
		<p class="analytics-note">План - прогон того же движения с нормативным водителем: скорость по ограничениям, разгон и торможение, светофоры, средняя стоянка. Приехав раньше плана, автобус ждёт на остановке.</p>
		<dl class="analytics-metrics">
			<div><dt>Плановое отправление</dt><dd>{{ date(trip.plannedAt) }}</dd></div>
			<div><dt>Первая GPS-точка</dt><dd>{{ date(trip.firstObservedAt) }}</dd></div>
			<div><dt>Последняя GPS-точка</dt><dd>{{ date(trip.lastObservedAt) }}</dd></div>
			<div><dt>Последняя плановая остановка</dt><dd>{{ date(result.lastPlannedStop) }}</dd></div>
			<div><dt>Последнее подтверждённое прибытие</dt><dd>{{ date(result.lastActualStop) }}</dd></div>
			<div>
				<dt>Пройдено остановок за рейс</dt>
				<dd>{{ percent(report.visited, result.totalStops) }} ({{ report.visited }} из {{ result.totalStops }})</dd>
			</div>
		</dl>

		<h3>Остановки за период</h3>
		<p v-if="result.plannedStops">
			Из запланированных на период остановок пройдено в этот же период
			<strong>{{ percent(result.visited, result.plannedStops) }}</strong> ({{ result.visited }} из {{ result.plannedStops }}).
		</p>
		<p v-else>На выбранный период остановки не запланированы.</p>
		<div v-if="result.stops.length" class="analytics-table" role="region" aria-label="Расписание и прибытия за период" tabindex="0">
			<table>
				<thead>
					<tr>
						<th scope="col">Остановка</th>
						<th scope="col">По плану</th>
						<th scope="col">По факту</th>
						<th scope="col">Разница</th>
						<th scope="col">Статус</th>
					</tr>
				</thead>
				<tbody>
					<tr v-for="(stop, index) in result.stops" :key="index">
						<th scope="row">{{ stop.name }}</th>
						<td>{{ date(stop.planned) }}</td>
						<td>{{ date(stop.actual) }}</td>
						<td>{{ stop.actual ? delta(stop.deltaSeconds) : '—' }}</td>
						<td><StatusBadge :badge="stopBadge(stop.status)" /></td>
					</tr>
				</tbody>
			</table>
		</div>
		<p v-else>За выбранный период нет плановых или фактических прибытий.</p>

		<h3>Сходы с маршрута</h3>
		<p v-if="!result.deviations.length">Подтверждённых сходов за рейс нет.</p>
		<template v-else>
			<p>За весь рейс — {{ result.deviations.length }}, пересекают период — {{ result.periodDeviationCount }}.
				Длительность и расстояние указаны за каждый сход целиком.</p>
			<div class="analytics-table" role="region" aria-label="Все сходы с маршрута за рейс" tabindex="0">
				<table>
					<thead>
						<tr>
							<th scope="col">Начало</th>
							<th scope="col">Конец</th>
							<th scope="col">Улица по плану</th>
							<th scope="col">Участок, км от начала</th>
							<th scope="col">Длительность</th>
							<th scope="col">Макс. отклонение</th>
							<th scope="col">Период</th>
						</tr>
					</thead>
					<tbody>
						<tr v-for="event in result.deviations" :key="event.startIndex">
							<td>{{ date(event.startedAt) }}</td>
							<td>{{ date(event.endedAt) }}</td>
							<td>{{ event.street || '—' }}</td>
							<td>{{ routeSection(event) }}</td>
							<td>{{ seconds.format(event.durationSeconds) }} с</td>
							<td>{{ wholeMeters.format(event.maxDistanceM) }} м</td>
							<td>{{ event.inPeriod == null ? 'Время неизвестно' : event.inPeriod ? 'Пересекает период' : 'Вне периода' }}</td>
						</tr>
					</tbody>
				</table>
			</div>
		</template>

		<template v-if="checks.length">
			<h3>Заложено генератором и найдено</h3>
			<p class="analytics-note">Сверка за весь рейс: событие найдено, если найденное пересекается с заложенным по времени (±{{ plannedEventMatchMarginSeconds }} с).</p>
			<div class="analytics-table" role="region" aria-label="Заложенные события и что нашёл детектор" tabindex="0">
				<table>
					<thead>
						<tr>
							<th scope="col">Заложено</th>
							<th scope="col">Время</th>
							<th scope="col">Где</th>
							<th scope="col">Ожидаем</th>
							<th scope="col">Найдено</th>
						</tr>
					</thead>
					<tbody>
						<tr v-for="(check, index) in checks" :key="index">
							<th scope="row">{{ check.kind }}</th>
							<td>{{ check.time }}</td>
							<td>{{ check.place }}</td>
							<td>{{ check.expected }}</td>
							<td class="analytics-check"><StatusBadge :badge="checkBadge(check.ok)" /> {{ check.result }}</td>
						</tr>
					</tbody>
				</table>
			</div>
		</template>

		<template v-if="hasVerdict">
			<h3>Причины {{ report.passed ? 'зачёта' : 'незачёта' }} по всему рейсу</h3>
			<ul class="analytics-reasons">
				<li v-for="reason in reasons" :key="reason">{{ reason }}</li>
			</ul>
		</template>
		<p v-else class="analytics-note">{{ pendingReason }}</p>
	</section>
</template>
