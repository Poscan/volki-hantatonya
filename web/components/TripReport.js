import { clock, eventNames, seconds, stopStatuses, tripStatuses, wholeMeters } from '../shared/format.js';

const { computed } = Vue;
const sampleTime = (sample) => Date.parse(sample?.at);

function scheduleTolerance(rules) {
	return Number.isFinite(rules?.earlySeconds) && Number.isFinite(rules?.lateSeconds)
		? '−' + rules.earlySeconds + ' / +' + rules.lateSeconds + ' с от плана' : '';
}

function eventText(event, stops) {
	const range = event.from === event.to ? clock(event.from) : clock(event.from) + '–' + clock(event.to);
	return [eventNames[event.kind] ?? event.kind, stops?.[event.stopIndex]?.name, range].filter(Boolean).join(' · ');
}

export default {
	props: { trip: { type: Object, required: true } },
	emits: ['focus'],
	setup(props, { emit }) {
		const report = computed(() => props.trip.report);
		const finished = computed(() => !props.trip.status || props.trip.status === 'completed');
		const verdict = computed(() => finished.value ? (report.value.passed ? 'Зачёт' : 'Незачёт')
			: props.trip.gpsUnavailable ? 'GPS недоступен' : tripStatuses[props.trip.status]);
		const reasons = computed(() => {
			const actual = report.value;
			const list = actual.deviations.length ? ['Сходы с маршрута: ' + actual.deviations.length] : [];
			for (const [key, label] of [['late', 'опоздания'], ['early', 'опережения'], ['missed', 'пропуски остановок']]) {
				const count = actual.stops.filter((stop) => stop.status === key).length;
				if (count) list.push(label + ' — ' + count);
			}
			return list.join(', ');
		});
		const missingGeometry = computed(() => finished.value && report.value.deviations.some((event) => {
			const { telemetry, roadDetours } = props.trip;
			return !roadDetours?.some((detour) => sampleTime(telemetry[event.startIndex]) <= Date.parse(detour.to) &&
				Date.parse(detour.from) <= sampleTime(telemetry[event.endIndex]));
		}));
		const coverage = computed(() => report.value.stops.length ? Math.round(report.value.visited / report.value.stops.length * 100) : 0);

		function deviationText(event) {
			const { telemetry } = props.trip;
			const from = event.plannedStart && wholeMeters.format(event.plannedStart.distanceM);
			const to = event.plannedEnd && wholeMeters.format(event.plannedEnd.distanceM);
			const section = from && to ? 'По плану ' + (from === to ? from : from + ' → ' + to) + ' м от начала'
				: 'GPS-точки ' + (event.startIndex + 1) + '–' + (event.endIndex + 1);
			return [clock(telemetry[event.startIndex]?.at) + '–' + clock(telemetry[event.endIndex]?.at), event.durationSeconds + ' с',
				'до ' + wholeMeters.format(event.maxDistanceM) + ' м от плана', event.street, section].filter(Boolean).join(' · ');
		}

		function focus(event) {
			const location = event.plannedPeak?.position ?? event.plannedStart?.position ?? props.trip.telemetry[event.startIndex]?.position;
			if (location) emit('focus', location);
		}

		return { report, finished, verdict, coverage, reasons, missingGeometry, deviationText, focus,
			scheduleTolerance, eventText, clock, seconds, stopStatuses };
	},
	template: `
		<section v-if="report" class="trip trip-report">
			<h2 :class="finished ? (report.passed ? 'trip__pass' : 'trip__fail') : ''">{{ verdict }}</h2>
			<p class="trip__identity">Рейс {{ trip.id }} · автобус {{ trip.vehicleId }}</p>
			<p v-if="trip.gpsUnavailable">Последняя точка GPS · {{ clock(trip.telemetry.at(-1)?.at) }}</p>
			<p>Остановки {{ report.visited }}/{{ report.stops.length }} ({{ coverage }}%) · сходы {{ report.deviations.length }}</p>
			<p>Допуск от маршрута · {{ report.thresholdM }} м<span v-if="trip.status"> · По плану {{ clock(trip.plannedAt) }} · GPS-точек {{ trip.telemetry.length }}</span></p>
			<p v-if="report.signalWait?.matched">Ожидание на светофорах · план {{ seconds.format(report.signalWait.plannedSeconds) }} с ·
				факт {{ seconds.format(report.signalWait.actualSeconds) }} с. Плановое ожидание входит в график остановок.</p>
			<p v-else-if="report.signalWait">Светофоры включены · для траектории нет данных о проездах.</p>
			<p v-if="reasons || finished">{{ reasons || 'Все остановки пройдены вовремя. Сходов нет.' }}</p>
			<ul v-if="report.deviations.length">
				<li v-for="event in report.deviations" :key="event.startIndex">
					<button type="button" class="link-btn" @click="focus(event)">{{ deviationText(event) }}</button>
				</li>
			</ul>
			<p v-if="missingGeometry">У части сходов нет сохранённой дорожной геометрии. Их параметры доступны в отчёте.</p>
			<details>
				<summary>График остановок</summary>
				<p v-if="scheduleTolerance(report)">Допуск {{ scheduleTolerance(report) }}</p>
				<ul><li v-for="(stop, index) in report.stops" :key="index">
					{{ stop.name }} · {{ clock(stop.planned) }} → {{ clock(stop.actual) }}
					<span v-if="stop.actual && stop.deltaSeconds">({{ stop.deltaSeconds > 0 ? '+' : '' }}{{ stop.deltaSeconds }} с)</span>
					· {{ stopStatuses[stop.status] }}
				</li></ul>
			</details>
			<section v-if="trip.status" class="trip-report__comparison">
				<h3>Сверка с разметкой</h3>
				<template v-if="trip.comparison">
					<p>Допуски проверки · {{ scheduleTolerance(report) || 'не сохранены' }}</p>
					<p v-if="trip.comparison.reference?.schedule">Допуски эталонной разметки · {{ scheduleTolerance(trip.comparison.reference.schedule) }}</p>
					<p v-else-if="trip.comparison.reference?.presetLateShiftSeconds">Эталонная разметка · базовый сдвиг выезда +{{ trip.comparison.reference.presetLateShiftSeconds }} с.</p>
					<p v-else>Допуски эталонной разметки не сохранены.</p>
					<p>Правила проверки · порог схода {{ report.thresholdM }} м, от {{ report.minDeviationSeconds }} с ·
						минимум {{ (report.minStopFraction * 100).toLocaleString('ru-RU', { maximumFractionDigits: 6 }) }}% остановок</p>
					<p v-if="Number.isFinite(trip.comparison.scheduleMatchToleranceSeconds)">Сопоставление событий расписания ·
						до {{ trip.comparison.scheduleMatchToleranceSeconds }} с между интервалами, если отсутствует индекс остановки.</p>
					<p>Совпадения · {{ trip.comparison.matches?.length ?? 0 }} / Пропуски · {{ trip.comparison.missed?.length ?? 0 }} /
						Ложные срабатывания · {{ trip.comparison.falsePositives?.length ?? 0 }}</p>
					<details v-if="trip.comparison.matches?.length || trip.comparison.missed?.length || trip.comparison.falsePositives?.length">
						<summary>События сверки</summary>
						<ul>
							<li v-for="(pair, index) in trip.comparison.matches" :key="'match-' + index">Совпадение · {{ eventText(pair.detected, report.stops) }} / разметка {{ eventText(pair.label, report.stops) }}</li>
							<li v-for="(event, index) in trip.comparison.missed" :key="'missed-' + index">Пропуск · {{ eventText(event, report.stops) }}</li>
							<li v-for="(event, index) in trip.comparison.falsePositives" :key="'false-' + index">Ложное срабатывание · {{ eventText(event, report.stops) }}</li>
						</ul>
					</details>
				</template>
				<p v-else>Результат сверки появится после финиша.</p>
			</section>
			<details v-if="trip.injected?.length">
				<summary>Заложенные события</summary>
				<ul><li v-for="(event, index) in trip.injected" :key="index">{{ eventText(event, report.stops) }}</li></ul>
			</details>
		</section>
	`,
};
