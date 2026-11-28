<script setup>
import { computed, nextTick, ref, watch } from 'vue';
import { detourEvents } from '../shared/simulation-detour.js';
import { tripClock } from '../shared/simulation-timeline.js';

const props = defineProps({
	plan: { type: Object, required: true },
	visited: { type: Number, required: true },
	elapsed: { type: Number, required: true },
});
const emit = defineEmits(['locate']);
const list = ref(null);
const open = ref(window.innerWidth > 1000);

const rows = computed(() => {
	const stops = props.plan.stops.map((stop, index) => ({ key: 'stop-' + stop.id + '-' + index, stop, index, seconds: stop.seconds }));
	const events = detourEvents(props.plan).map((event, index) => ({ key: 'event-' + index, event, seconds: event.seconds }));
	const merged = [];
	let next = 0;
	for (const row of stops) {
		while (next < events.length && events[next].seconds < row.seconds) merged.push(events[next++]);
		merged.push(row);
	}
	return merged.concat(events.slice(next));
});

function rowClass(row) {
	if (row.event) return ['simulation-journal__event', 'is-' + row.event.kind, { 'is-visited': row.seconds <= props.elapsed }];
	const { index } = row;
	return {
		'is-visited': index < props.visited,
		'is-next': index === props.visited,
		'is-return-start': index === props.plan.turnaround?.stopIndex + 1,
	};
}

watch(() => props.visited, async (count) => {
	if (!open.value || !count) return;
	await nextTick();
	const row = list.value?.querySelector('[data-stop-index="' + (count - 1) + '"]');
	const view = list.value;
	if (row && view && row.offsetTop + row.offsetHeight > view.scrollTop + view.clientHeight) {
		view.scrollTop = row.offsetTop - view.clientHeight / 2;
	}
});
</script>

<template>
	<details class="simulation-journal" :open="open" @toggle="open = $event.target.open">
		<summary>Журнал остановок <span>{{ visited }} / {{ plan.stops.length }}</span></summary>
		<ol ref="list" aria-label="Остановки по маршруту, время прибытия и события объезда">
			<li v-for="row in rows" :key="row.key" :class="rowClass(row)" :data-stop-index="row.stop ? row.index : undefined">
				<time>{{ tripClock(plan.departureAt, row.seconds) }}</time>
				<button v-if="row.event" class="link-btn" type="button" @click="emit('locate', { position: row.event.position })">
					{{ row.event.title }}
					<small v-if="row.event.note">{{ row.event.note }}</small>
				</button>
				<button v-else class="link-btn" type="button" @click="emit('locate', row.stop)">
					{{ row.stop.name }}
					<small v-if="row.index === 0">Старт · туда</small>
					<small v-else-if="row.index === plan.turnaround?.stopIndex">
						Конечная · отправление обратно {{ tripClock(plan.departureAt, plan.turnaround.departureSeconds) }}
					</small>
					<small v-else-if="row.index === plan.stops.length - 1">Финиш на исходной остановке</small>
					<small v-else-if="row.index === plan.turnaround?.stopIndex + 1">Обратный путь</small>
				</button>
			</li>
		</ol>
	</details>
</template>
