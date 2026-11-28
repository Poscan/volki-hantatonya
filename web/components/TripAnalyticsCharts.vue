<script setup>
import { computed, ref, watch } from 'vue';
import AnalyticsTimeChart from './AnalyticsTimeChart.vue';
import { localDateTime } from '../shared/format.js';
import { analyticsSeries } from '../shared/analytics-series.js';

const props = defineProps({ result: { type: Object, required: true } });
const panels = computed(() => analyticsSeries(props.result));
const active = ref(null);
watch(() => props.result, () => { active.value = null; });
</script>

<template>
	<section class="analytics-dashboard" aria-labelledby="analytics-charts">
		<header>
			<h3 id="analytics-charts">Графики за выбранный период</h3>
			<time v-if="active !== null" :datetime="new Date(active).toISOString()">{{ localDateTime.format(active) }}</time>
		</header>
		<div class="analytics-dashboard__grid">
			<AnalyticsTimeChart v-for="panel in panels" :key="panel.title" :panel="panel"
				:start="result.start" :end="result.end" :active="active" @inspect="active = $event" />
		</div>
	</section>
</template>
