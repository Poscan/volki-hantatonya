<script setup>
import { ref } from 'vue';
import AssessmentMap from './AssessmentMap.vue';
import MapWorkspace from './MapWorkspace.vue';
import { clock } from '../shared/format.js';

defineProps({
	title: { type: String, required: true },
	fleet: Boolean,
	trip: Object,
	trips: { type: Array, default: () => [] },
	match: Object,
	simulationAt: [Number, String],
	focus: Object,
	replayAt: Number,
});
const emit = defineEmits(['select']);
const assessmentMap = ref(null);
const showSignals = ref(true);
const showBasemap = ref(false);
</script>

<template>
	<MapWorkspace :title="title" wide>
		<template #map="{ fitOptions }">
			<AssessmentMap ref="assessmentMap" :trip="trip" :trips="trips" :match="match"
				:simulation-at="simulationAt" :focus="focus" :replay-at="replayAt" :fit-options="fitOptions"
				:show-signals="showSignals" :show-basemap="showBasemap" @select="emit('select', $event)" />
		</template>

		<details class="assessment-map-tools">
			<summary>Слои карты и легенда</summary>
			<div class="assessment-map-tools__body">
				<label class="toggle"><input v-model="showBasemap" type="checkbox"> Онлайн-подложка OpenStreetMap</label>
				<label v-if="simulationAt" class="toggle">
					<input v-model="showSignals" type="checkbox"> Светофоры · симуляция фаз
				</label>
				<ul v-if="trip || trips.length" class="map-key" aria-label="Обозначения на карте">
					<li><i class="map-key__plan"></i>План</li>
					<li><i class="map-key__track"></i>GPS-трек</li>
					<li><i class="map-key__detour"></i>Сход по дорогам</li>
					<li v-if="match"><i class="map-key__match"></i>По дорогам (OSRM)</li>
					<li v-if="trips.length"><i class="map-key__track map-key__point"></i>Финиш с зачётом</li>
					<li v-if="trips.length"><i class="map-key__detour map-key__point"></i>Финиш без зачёта</li>
				</ul>
			</div>
		</details>
		<div v-if="trip || trips.length" class="assessment-map-tools__actions">
			<ElButton v-if="trip" link type="primary" size="small" native-type="button" @click="assessmentMap?.fit()">
				Показать весь маршрут
			</ElButton>
			<ElButton v-if="trips.length > 1 || (!trip && trips.length)" link type="primary" size="small" native-type="button"
				@click="assessmentMap?.fit(true)">Общий вид</ElButton>
			<time v-if="simulationAt">{{ clock(simulationAt) }}</time>
		</div>
		<div class="assessment-sidebar" :class="{ trip: fleet }">
			<slot />
		</div>
	</MapWorkspace>
</template>
