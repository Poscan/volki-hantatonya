<script setup>
import { computed, nextTick, ref, watch } from 'vue';
import { tripClock } from '../shared/simulation-timeline.js';

const props = defineProps({
	plan: { type: Object, required: true },
	visited: { type: Number, required: true },
});
const emit = defineEmits(['locate']);
const list = ref(null);
const open = ref(window.innerWidth > 1000);
const times = computed(() => props.plan.stops.map(({ seconds }) => tripClock(props.plan.departureAt, seconds)));

watch(() => props.visited, async (count) => {
	if (!open.value || !count) return;
	await nextTick();
	const row = list.value?.children[count - 1];
	const view = list.value;
	if (row && view && row.offsetTop + row.offsetHeight > view.scrollTop + view.clientHeight) {
		view.scrollTop = row.offsetTop - view.clientHeight / 2;
	}
});
</script>

<template>
	<details class="simulation-journal" :open="open" @toggle="open = $event.target.open">
		<summary>Журнал остановок <span>{{ visited }} / {{ plan.stops.length }}</span></summary>
		<ol ref="list" aria-label="Остановки по маршруту и время прибытия">
			<li v-for="(stop, index) in plan.stops" :key="stop.id + '-' + index"
				:class="{ 'is-visited': index < visited, 'is-next': index === visited, 'is-return-start': index === plan.turnaround?.stopIndex + 1 }">
				<time>{{ times[index] }}</time>
				<button class="link-btn" type="button" @click="emit('locate', stop)">
					{{ stop.name }}
					<small v-if="index === 0">Старт · туда</small>
					<small v-else-if="index === plan.turnaround?.stopIndex">
						Конечная · отправление обратно {{ tripClock(plan.departureAt, plan.turnaround.departureSeconds) }}
					</small>
					<small v-else-if="index === plan.stops.length - 1">Финиш на исходной остановке</small>
					<small v-else-if="index === plan.turnaround?.stopIndex + 1">Обратный путь</small>
				</button>
			</li>
		</ol>
	</details>
</template>
