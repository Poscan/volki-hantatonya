<script setup>
import { computed, onMounted, onUnmounted, ref, watchEffect } from 'vue';
import { seconds } from '../shared/format.js';
import { chartLeft, chartRight, drawTimeChart } from '../shared/time-chart.js';

const props = defineProps({
	panel: { type: Object, required: true },
	start: { type: Number, required: true },
	end: { type: Number, required: true },
	active: { type: Number, default: null },
});
const emit = defineEmits(['inspect']);
const plot = ref(null);
const canvas = ref(null);
const width = ref(0);
let resize;

const available = computed(() => props.panel.available !== false && props.panel.series.some(({ points }) => points.length));
const visibleBands = computed(() => (props.panel.bands ?? []).flatMap(({ intervals }) =>
	intervals.filter((band) => band.end >= props.start && band.start <= props.end)));
const showPlot = computed(() => available.value || visibleBands.value.length > 0);
const times = computed(() => {
	if (!available.value) return [];
	return [...new Set(props.panel.series.flatMap(({ points }) => points.map(({ time }) => time)))].sort((a, b) => a - b);
});

function nearest(points, time, timeOf) {
	let first = 0;
	let last = points.length;
	while (first < last) {
		const middle = Math.floor((first + last) / 2);
		if (timeOf(points[middle]) < time) first = middle + 1;
		else last = middle;
	}
	const before = points[first - 1];
	const after = points[first];
	if (before == null) return after;
	if (after == null) return before;
	return time - timeOf(before) < timeOf(after) - time ? before : after;
}

const timestamp = (point) => point.time;

function currentPoint(series) {
	const time = props.active;
	if (time == null || !available.value) return null;
	if (series.mode === 'step') return series.points.findLast((point) => point.time <= time);
	if (series.mode !== 'points' && props.panel.bands?.some((band) =>
		band.gap && band.intervals.some(({ start, end }) => time > start && time < end))) return null;
	const point = nearest(series.points, time, timestamp);
	const tolerance = series.mode === 'points' ? 0 : 7_500;
	return point && Math.abs(point.time - time) <= tolerance ? point : null;
}

const readings = computed(() => props.panel.series.map(currentPoint));

function inspectPointer(event) {
	const bounds = plot.value.getBoundingClientRect();
	const plotWidth = bounds.width - chartLeft - chartRight;
	const offset = event.clientX - bounds.left - chartLeft;
	if (plotWidth <= 0 || offset < 0 || offset > plotWidth) {
		emit('inspect', null);
		return;
	}
	const span = props.end - props.start;
	const time = props.start + offset / plotWidth * span;
	const snap = nearest(times.value, time, (value) => value);
	emit('inspect', snap != null && Math.abs(snap - time) <= span * 14 / plotWidth ? snap : Math.round(time));
}

function step(direction) {
	const options = times.value;
	if (!options.length) return;
	const current = props.active ?? (direction > 0 ? -Infinity : Infinity);
	const time = direction > 0 ? options.find((time) => time > current) : options.findLast((time) => time < current);
	emit('inspect', time ?? (direction > 0 ? options.at(-1) : options[0]));
}

onMounted(() => {
	resize = new ResizeObserver(([entry]) => { width.value = entry.contentRect.width; });
	resize.observe(plot.value);
});
onUnmounted(() => resize?.disconnect());
watchEffect(() => {
	if (canvas.value && width.value > chartLeft + chartRight && showPlot.value) {
		drawTimeChart(canvas.value, width.value, props.panel, props.start, props.end, props.active);
	}
});
</script>

<template>
	<section class="time-chart">
		<h3>{{ panel.title }} <span>{{ panel.unit }}</span></h3>
		<div ref="plot" class="time-chart__plot" :tabindex="available ? 0 : undefined"
			:aria-label="available ? panel.title + '. Стрелки влево и вправо для просмотра значений.' : undefined"
			@pointermove="inspectPointer" @pointerleave="emit('inspect', null)"
			@keydown.left.prevent="step(-1)" @keydown.right.prevent="step(1)"
			@keydown.esc="emit('inspect', null)">
			<canvas v-if="showPlot" ref="canvas" aria-hidden="true" />
			<p v-else>За период нет данных</p>
		</div>
		<ul class="time-chart__legend" :aria-label="'Легенда графика «' + panel.title + '»'">
			<li v-for="(series, i) in panel.series" :key="series.label" :style="{ '--series-color': series.color }">
				<i aria-hidden="true" /> {{ series.label }}
				<strong v-if="active !== null">{{ readings[i] ? seconds.format(readings[i].value) + ' ' + panel.unit : '—' }}</strong>
				<span v-if="readings[i]?.label">{{ readings[i].label }}</span>
			</li>
			<li v-for="line in panel.lines" :key="line.label" class="time-chart__limit" :style="{ '--series-color': line.color }">
				<i aria-hidden="true" /> {{ line.label }} {{ seconds.format(line.value) }} {{ panel.unit }}
			</li>
			<li v-for="band in panel.bands" :key="band.label" class="time-chart__band" :style="{ '--series-color': band.color }">
				<i aria-hidden="true" /> {{ band.label }}
			</li>
		</ul>
	</section>
</template>
