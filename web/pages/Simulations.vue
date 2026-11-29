<script setup>
import { computed, onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue';
import MapWorkspace from '../components/MapWorkspace.vue';
import SimulationRouteMap from '../components/SimulationRouteMap.vue';
import SimulationTripLog from '../components/SimulationTripLog.vue';
import { trafficClock, trafficColors } from '../shared/road-traffic.js';
import { activeClosures, closurePeriod, closureRequests, detourCost, detourReport } from '../shared/simulation-detour.js';
import { adjacentDuplicateIndex, isWholeNumberInRange } from '../shared/simulation-inputs.js';
import { elapsedLabel, tripClock } from '../shared/simulation-timeline.js';
import { fleetProgress, tripProgress } from '../shared/simulation-stats.js';
import './simulations.css';

const api = '/api/v1/simulation';
const map = ref(null);
const stops = shallowRef([]);
const selected = shallowRef([]);
const plan = shallowRef(null);
const basePlan = shallowRef(null);
const placingClosure = ref(false);
const replanning = ref(false);
const detourError = ref('');
const number = ref('');
const departure = ref('08:00');
const departureDate = ref(new Date(Date.now() + 5 * 3600_000).toISOString().slice(0, 10));
const departureAt = computed(() => departureDate.value + 'T' + (departure.value || '08:00') + ':00+05:00');
const query = ref('');
const maxStops = ref(25);
const minBuses = ref(1);
const maxBuses = ref(10);
const minIntervalMinutes = ref(1);
const maxIntervalMinutes = ref(60);
const buses = ref(1);
const intervalMinutes = ref(5);
const shownBus = ref(0);
const showBusStats = ref(false);
const loadingStops = ref(true);
const turnsAvailable = ref(false);
const building = ref(false);
const catalogError = ref('');
const routeError = ref('');
const useTraffic = ref(false);
const trafficLayer = shallowRef(null);
const trafficLoading = ref(false);
const trafficError = ref('');
const elapsed = ref(0);
const playing = ref(false);
const started = ref(false);
const rate = ref(30);
const lifetime = new AbortController();
let request;
let detourRequest;
let frame;

const searchTerm = computed(() => query.value.trim().toLocaleLowerCase('ru').replaceAll('ё', 'е'));
const matches = computed(() => {
	if (!searchTerm.value) return [];
	return stops.value.filter((stop) =>
		stop.name.toLocaleLowerCase('ru').replaceAll('ё', 'е').includes(searchTerm.value) || stop.id === searchTerm.value).slice(0, 8);
});
const duplicateStop = computed(() => adjacentDuplicateIndex(selected.value));
const busCountError = computed(() => isWholeNumberInRange(buses.value, minBuses.value, maxBuses.value)
	? '' : 'Введите целое число автобусов от ' + minBuses.value + ' до ' + maxBuses.value + '.');
const intervalEnabled = computed(() => buses.value > 1);
const intervalError = computed(() => intervalEnabled.value && !isWholeNumberInRange(intervalMinutes.value, minIntervalMinutes.value, maxIntervalMinutes.value)
	? 'Введите целое число минут от ' + minIntervalMinutes.value + ' до ' + maxIntervalMinutes.value + '.' : '');
const ready = computed(() => Boolean(number.value.trim()) && selected.value.length >= 2 && duplicateStop.value === -1 &&
	turnsAvailable.value && departureDate.value && departure.value && !busCountError.value && !intervalError.value &&
	!building.value && !trafficLoading.value);
const fleet = computed(() => plan.value ? [plan.value, ...(plan.value.followers ?? [])] : []);
const intervalSeconds = computed(() => plan.value?.intervalSeconds ?? 0);
const shown = computed(() => fleet.value[Math.min(shownBus.value, fleet.value.length - 1)] ?? null);
const shownOffset = computed(() => Math.min(shownBus.value, fleet.value.length - 1) * intervalSeconds.value);
const shownStarted = computed(() => started.value && elapsed.value >= shownOffset.value);
const shownProgress = computed(() => shown.value ? tripProgress(shown.value, shownStarted.value ? elapsed.value - shownOffset.value : -1) : null);
const shownElapsed = computed(() => shownProgress.value?.elapsed ?? 0);
const tripEnd = computed(() => fleet.value.reduce((end, bus, i) => Math.max(end, i * intervalSeconds.value + bus.durationSeconds), 0));
const finished = computed(() => plan.value && elapsed.value >= tripEnd.value);
const shownFinished = computed(() => shown.value && shownElapsed.value >= shown.value.durationSeconds);
const turnaround = computed(() => shown.value?.turnaround);
const returning = computed(() => turnaround.value && shownElapsed.value >= turnaround.value.departureSeconds);
const atTerminus = computed(() => turnaround.value && shownElapsed.value >= turnaround.value.arrivalSeconds && !returning.value);
const visited = computed(() => shownProgress.value?.visited ?? 0);
const nextStop = computed(() => shown.value?.stops[visited.value || 1]);
const showFleetStats = computed(() => fleet.value.length > 1 && !showBusStats.value);
const stats = computed(() => showFleetStats.value ? fleetProgress(fleet.value, elapsed.value, intervalSeconds.value) : shownProgress.value);
const trafficBucket = computed(() => Math.floor((Date.parse(departureAt.value) / 1000 + elapsed.value) / 30));
const trafficTime = computed(() => Number.isFinite(trafficBucket.value) ? trafficClock(trafficBucket.value * 30) : null);
const waitingForSignal = computed(() => shown.value?.signalWaits.some(({ fromSeconds, toSeconds }) =>
	shownElapsed.value >= fromSeconds && shownElapsed.value < toSeconds));
const numberFormat = new Intl.NumberFormat('ru-RU', { maximumFractionDigits: 2 });
const closures = computed(() => activeClosures(plan.value));
const incidents = computed(() => detourReport(shown.value, shownElapsed.value));

async function loadStops() {
	catalogError.value = '';
	loadingStops.value = true;
	try {
		const response = await fetch(api + '/stops', { signal: lifetime.signal });
		if (!response.ok) throw new Error();
		const data = await response.json();
		if (lifetime.signal.aborted) return;
		stops.value = data.stops;
		maxStops.value = data.maxStops;
		minBuses.value = data.minBuses ?? 1;
		maxBuses.value = data.maxBuses;
		minIntervalMinutes.value = Math.ceil((data.minIntervalSeconds ?? 1) / 60);
		maxIntervalMinutes.value = Math.floor(data.maxIntervalSeconds / 60);
		turnsAvailable.value = data.turnRestrictionsAvailable;
	} catch {
		if (!lifetime.signal.aborted) catalogError.value = 'Не удалось загрузить автобусные остановки.';
	} finally {
		if (!lifetime.signal.aborted) loadingStops.value = false;
	}
}

function addStop(stop, locate = false) {
	const next = [...selected.value, stop];
	if (adjacentDuplicateIndex(next) !== -1) {
		if (duplicateStop.value === -1) routeError.value = 'Эта остановка уже последняя в списке.';
		return;
	}
	if (selected.value.length >= maxStops.value) {
		routeError.value = 'Можно выбрать до ' + maxStops.value + ' остановок.';
		return;
	}
	selected.value = next;
	query.value = '';
	if (locate) map.value?.locate(stop);
}

function moveStop(index, delta) {
	const moved = [...selected.value];
	[moved[index], moved[index + delta]] = [moved[index + delta], moved[index]];
	selected.value = moved;
}

function removeStop(index) {
	selected.value = selected.value.filter((_, i) => i !== index);
}

function invalidatePlan() {
	request?.abort();
	request = undefined;
	building.value = false;
	routeError.value = '';
	shownBus.value = 0;
	showBusStats.value = false;
	resetPlayback();
	plan.value = null;
	basePlan.value = null;
}

function routeBody(closureList = [], traffic = useTraffic.value) {
	return JSON.stringify({
		number: number.value, stopIds: selected.value.map(({ id }) => id), departureAt: departureAt.value,
		useTraffic: traffic, closures: closureRequests(closureList),
		buses: buses.value, ...(buses.value > 1 ? { intervalSeconds: intervalMinutes.value * 60 } : {}),
	});
}

async function fetchPlan(body, signal) {
	const response = await fetch(api + '/route', {
		method: 'POST', headers: { 'Content-Type': 'application/json' }, body, signal,
	});
	if (!response.ok) throw new Error([422, 503].includes(response.status) ? (await response.text()).trim() : 'Не удалось построить маршрут.');
	return response.json();
}

async function buildRoute() {
	if (!ready.value) return;
	invalidatePlan();
	const controller = new AbortController();
	request = controller;
	building.value = true;
	try {
		const data = await fetchPlan(routeBody(), controller.signal);
		if (!controller.signal.aborted) {
			basePlan.value = data;
			plan.value = data;
		}
	} catch (error) {
		if (!controller.signal.aborted) routeError.value = error.message || 'Не удалось построить маршрут.';
	} finally {
		if (request === controller) {
			request = undefined;
			building.value = false;
		}
	}
}

async function replanWithClosures(closureList) {
	detourRequest?.abort();
	const controller = new AbortController();
	detourRequest = controller;
	const wasPlaying = playing.value;
	pause();
	replanning.value = true;
	detourError.value = '';
	try {
		const data = await fetchPlan(routeBody(closureList), controller.signal);
		if (!controller.signal.aborted) plan.value = data;
	} catch (error) {
		if (!controller.signal.aborted) detourError.value = error.message || 'Не удалось перестроить маршрут.';
	} finally {
		if (detourRequest === controller) {
			detourRequest = undefined;
			replanning.value = false;
			if (wasPlaying && !finished.value) togglePlayback();
		}
	}
}

function closeRoad(position) {
	if (!plan.value || trafficLoading.value) return;
	placingClosure.value = false;
	void replanWithClosures([...plan.value.closures, { position, fromSeconds: elapsed.value }]);
}

function reopenRoad(index) {
	const closure = plan.value?.closures[index];
	if (!closure || closure.toSeconds !== undefined || replanning.value || trafficLoading.value || finished.value) return;
	const kept = plan.value.closures.filter((_, i) => i !== index);
	const reopened = elapsed.value > closure.fromSeconds ? [...kept, { ...closure, toSeconds: elapsed.value }] : kept;
	void replanWithClosures(reopened.sort((a, b) => a.fromSeconds - b.fromSeconds));
}

function clearClosures() {
	detourRequest?.abort();
	detourRequest = undefined;
	replanning.value = false;
	placingClosure.value = false;
	detourError.value = '';
	plan.value = basePlan.value;
}

async function changeTraffic(event) {
	const input = event.target;
	const enabled = input.checked;
	input.checked = useTraffic.value;
	const restart = started.value;
	if (restart && !window.confirm(
		'Новый план движения рассчитывается от начала рейса. Перезапустить рейс и сбросить прогресс и перекрытия?'
	)) return;
	trafficError.value = '';
	const controller = new AbortController();
	request = controller;
	trafficLoading.value = true;
	try {
		if (enabled && !trafficLayer.value) {
			const response = await fetch(api + '/traffic', { signal: controller.signal });
			if (!response.ok) throw new Error();
			const layer = await response.json();
			if (controller.signal.aborted) return;
			if (!layer.enabled) {
				trafficError.value = 'Учёт загруженности отключён в настройках сервера.';
				return;
			}
			trafficLayer.value = layer;
		}
		if (plan.value) {
			const keptClosures = restart ? [] : plan.value.closures;
			const newBase = await fetchPlan(routeBody([], enabled), controller.signal);
			const newPlan = keptClosures.length
				? await fetchPlan(routeBody(keptClosures, enabled), controller.signal)
				: newBase;
			if (controller.signal.aborted) return;
			if (restart) resetPlayback();
			basePlan.value = newBase;
			plan.value = newPlan;
		}
		useTraffic.value = enabled;
	} catch (error) {
		if (!controller.signal.aborted) trafficError.value = error.message || 'Не удалось загрузить дорожную загруженность.';
	} finally {
		if (request === controller) request = undefined;
		trafficLoading.value = false;
	}
}

function pause() {
	cancelAnimationFrame(frame);
	playing.value = false;
}

function resetPlayback() {
	pause();
	elapsed.value = 0;
	started.value = false;
	clearClosures();
}

function togglePlayback() {
	if (replanning.value || trafficLoading.value) return;
	if (playing.value) {
		pause();
		return;
	}
	if (!plan.value) return;
	if (finished.value) {
		clearClosures();
		elapsed.value = 0;
	}
	started.value = true;
	playing.value = true;
	let previous = performance.now();
	function advance(now) {
		elapsed.value = Math.min(tripEnd.value, elapsed.value + (now - previous) / 1000 * rate.value);
		previous = now;
		if (finished.value) pause();
		else frame = requestAnimationFrame(advance);
	}
	frame = requestAnimationFrame(advance);
}

watch([selected, number, departure, departureDate, buses, intervalMinutes], invalidatePlan);
onMounted(loadStops);
onBeforeUnmount(() => {
	lifetime.abort();
	request?.abort();
	detourRequest?.abort();
	pause();
});
</script>

<template>
	<MapWorkspace title="Симуляции" wide>
		<template #map="{ fitOptions }">
			<SimulationRouteMap ref="map" :stops="stops" :selected="selected" :plan="plan" :base-plan="basePlan" :elapsed="elapsed" :departure-at="departureAt" :interval-seconds="intervalSeconds"
				:placing-closure="placingClosure" :traffic-layer="useTraffic ? trafficLayer : null" :traffic-clock="trafficTime"
				:fit-options="fitOptions" @add="addStop" @close-road="closeRoad" @reopen-road="reopenRoad" />
		</template>

		<template v-if="plan" #right>
			<SimulationTripLog :plan="shown" :visited="visited" :elapsed="shownElapsed" @locate="map?.locate($event)" />
		</template>

		<template v-if="plan && started" #bottom>
			<section class="simulation-trip-stats" aria-label="Статистика поездки">
				<header>
					<template v-if="showFleetStats">
						<strong>Среднее по автобусам</strong>
						<span>{{ finished ? 'Завершили' : 'Выехали' }} {{ stats.count }} из {{ fleet.length }}</span>
					</template>
					<template v-else>
						<strong>Рейс {{ shown.number }}<template v-if="fleet.length > 1"> · автобус {{ shownBus + 1 }} из {{ fleet.length }}</template></strong>
						<span v-if="!shownStarted">Ещё не выехал</span>
						<span v-else-if="shownFinished">Завершён</span>
						<span v-else-if="!playing">Пауза</span>
						<span v-else-if="waitingForSignal">Ожидание зелёного</span>
						<span v-else-if="atTerminus">Стоянка на конечной</span>
						<span v-else>{{ returning ? 'В пути обратно' : 'В пути туда' }}</span>
					</template>
					<ElButton v-if="fleet.length > 1" link type="primary" size="small" native-type="button" @click="showBusStats = !showBusStats">
						{{ showFleetStats ? 'Автобус №' + (shownBus + 1) : 'Среднее' }}
					</ElButton>
				</header>
				<dl>
					<div><dt>Остановки</dt><dd>{{ numberFormat.format(stats.visited) }} / {{ numberFormat.format(stats.stops) }}</dd></div>
					<div><dt>Время в пути</dt><dd>{{ elapsedLabel(stats.elapsed) }}</dd></div>
					<div><dt>Пройдено</dt><dd>{{ numberFormat.format(stats.distanceM / 1000) }} км</dd></div>
					<div><dt>На светофорах</dt><dd>{{ elapsedLabel(stats.signalWaitSeconds) }}</dd></div>
					<div v-if="shown.trafficEnabled"><dt>Задержка от трафика</dt><dd>+{{ elapsedLabel(stats.trafficDelaySeconds) }}</dd></div>
					<template v-if="!showFleetStats && incidents.closures.length">
						<div><dt>Аварии</dt><dd>{{ incidents.closures.length }}</dd></div>
						<div><dt>Объезд</dt><dd>{{ detourCost(incidents) }}</dd></div>
						<div><dt>Пропущено</dt><dd>{{ incidents.skippedStops.length }} ост.</dd></div>
					</template>
				</dl>
				<ul v-if="!showFleetStats && incidents.closures.length" class="simulation-trip-stats__incidents" aria-label="Аварии и объезды">
					<li v-for="(closure, index) in incidents.closures" :key="'closure-' + index">
						<button class="link-btn" type="button" @click="map?.locate({ position: closure.roadPosition })">
							⛔ {{ closure.roadName || 'Дорога без названия' }}</button>
						<span>{{ closurePeriod(shown, closure, tripClock) }}</span>
					</li>
					<li v-for="(detour, index) in incidents.detours" :key="'detour-' + index">
						<span>Объезд {{ tripClock(shown.departureAt, detour.fromSeconds) }}-{{ tripClock(shown.departureAt, detour.toSeconds) }}</span>
						<span>{{ detourCost(detour) }}</span>
					</li>
					<li v-if="incidents.skippedStops.length">
						<span>Пропущены</span>
						<span>{{ incidents.skippedStops.map(({ name }) => name).join(', ') }}</span>
					</li>
				</ul>
			</section>
		</template>

		<form class="simulation-form" @submit.prevent="buildRoute">
			<label class="simulation-form__field">Номер рейса
				<ElInput v-model="number" maxlength="32" placeholder="Например, 11А" />
			</label>
			<div class="simulation-departure">
				<label class="simulation-form__field">Дата
					<input v-model="departureDate" type="date" required>
				</label>
				<label class="simulation-form__field">Старт по Сургуту
					<input v-model="departure" type="time" required>
				</label>
			</div>
			<div class="simulation-departure">
				<div>
					<label class="simulation-form__field">Автобусов
						<input v-model.number="buses" type="number" :min="minBuses" :max="maxBuses" step="1" required
							:aria-invalid="!!busCountError" :aria-describedby="busCountError ? 'simulation-bus-count-error' : undefined">
					</label>
					<p v-if="busCountError" id="simulation-bus-count-error" class="simulation-error" role="alert">{{ busCountError }}</p>
				</div>
				<div>
					<label class="simulation-form__field">Интервал, мин
						<input v-model.number="intervalMinutes" type="number" :min="minIntervalMinutes" :max="maxIntervalMinutes" step="1"
							:disabled="!intervalEnabled" required :aria-invalid="!!intervalError"
							:aria-describedby="intervalError ? 'simulation-interval-error' : undefined">
					</label>
					<p v-if="intervalError" id="simulation-interval-error" class="simulation-error" role="alert">{{ intervalError }}</p>
				</div>
			</div>
			<label class="simulation-traffic">
				<input type="checkbox" :checked="useTraffic" :disabled="playing || building || trafficLoading || replanning"
					@change="changeTraffic">
				Учитывать дорожную загруженность
			</label>
			<p v-if="trafficLoading" role="status">Обновляем учёт загруженности…</p>
			<p v-else-if="trafficError" class="simulation-error" role="alert">{{ trafficError }}</p>
			<div v-else-if="useTraffic && trafficLayer" class="road-traffic-legend">
				<p>Расчётная модель · шаг {{ trafficLayer.slot_minutes }} мин<span v-if="trafficTime">
					· {{ trafficTime.weekend ? 'выходной' : 'будни' }} · {{ trafficTime.label }} по Сургуту
				</span></p>
				<ul aria-label="Снижение скорости">
					<li><i :style="{ color: trafficColors[0] }"></i>До 2%</li>
					<li><i :style="{ color: trafficColors[1] }"></i>2–10%</li>
					<li><i :style="{ color: trafficColors[2] }"></i>Более 10%</li>
				</ul>
				<p v-if="trafficLayer.edges.length">Пунктиром показаны оценки для улиц и классов дорог.</p>
				<p v-else>На дорогах графа пока нет привязанных профилей.</p>
			</div>
			<label class="simulation-form__field">Найти остановку
				<ElInput v-model="query" type="search" clearable :disabled="loadingStops || !stops.length" placeholder="Название остановки" />
			</label>
			<p v-if="loadingStops" role="status">Загружаем остановки…</p>
			<div v-else-if="catalogError" role="alert">{{ catalogError }}
				<ElButton link type="primary" native-type="button" @click="loadStops">Повторить</ElButton>
			</div>
			<p v-else-if="!stops.length">В дорожной сети нет доступных остановок.</p>
			<p v-else-if="searchTerm && !matches.length" role="status">Остановки не найдены.</p>
			<ul v-if="matches.length" class="simulation-search" aria-label="Найденные остановки">
				<li v-for="stop in matches" :key="stop.id">
					<button type="button" @click="addStop(stop, true)">
						{{ stop.name }} <small>OSM {{ stop.id }}</small>
					</button>
				</li>
			</ul>
			<fieldset class="simulation-stops">
				<legend>Остановки по порядку</legend>
				<p v-if="!selected.length">Выберите минимум две остановки. Автобус проедет их по порядку и вернётся через них обратно.</p>
				<ol v-else>
					<li v-for="(stop, index) in selected" :key="stop.id + '-' + index">
						<button class="simulation-stops__name link-btn" type="button" @click="map?.locate(stop)">{{ stop.name }}</button>
						<div class="simulation-stops__actions">
							<button type="button" :aria-label="'Переместить вверх, остановка ' + (index + 1)"
								:disabled="index === 0" @click="moveStop(index, -1)">↑</button>
							<button type="button" :aria-label="'Переместить вниз, остановка ' + (index + 1)"
								:disabled="index === selected.length - 1" @click="moveStop(index, 1)">↓</button>
							<button type="button" :aria-label="'Удалить остановку ' + (index + 1)" @click="removeStop(index)">×</button>
						</div>
					</li>
				</ol>
				<p v-if="duplicateStop !== -1" class="simulation-error" role="alert">
					Соседние остановки №{{ duplicateStop + 1 }} и №{{ duplicateStop + 2 }} совпадают.
				</p>
			</fieldset>
			<div class="simulation-form__actions">
				<ElButton type="primary" native-type="submit" :disabled="!ready" :loading="building">Построить оптимальный маршрут</ElButton>
				<ElButton v-if="selected.length" link native-type="button" @click="selected = []">Очистить</ElButton>
			</div>
			<p v-if="!loadingStops && !catalogError && !turnsAvailable" class="simulation-error" role="alert">
				В текущем снимке OSM нет данных о запретах поворотов. Маршруты доступны после обновления снимка.
			</p>
			<p v-else-if="routeError" class="simulation-error" role="alert">{{ routeError }}</p>
		</form>

		<section v-if="plan" class="simulation-preview" aria-labelledby="simulation-preview-title">
			<header>
				<h2 id="simulation-preview-title">Рейс {{ plan.number }}</h2>
				<ElButton link type="primary" native-type="button" @click="map?.fit()">Показать маршрут</ElButton>
			</header>
			<p>{{ numberFormat.format(shown.distanceM / 1000) }} км · {{ elapsedLabel(shown.durationSeconds) }} · {{ shown.stops.length }} ост.</p>
			<dl v-if="turnaround" class="simulation-directions">
				<div>
					<dt>Туда</dt>
					<dd>{{ numberFormat.format(turnaround.distanceM / 1000) }} км · {{ elapsedLabel(turnaround.arrivalSeconds) }}</dd>
				</div>
				<div class="simulation-directions__return">
					<dt>Обратно</dt>
					<dd>{{ numberFormat.format((shown.distanceM - turnaround.distanceM) / 1000) }} км · {{ elapsedLabel(shown.durationSeconds - turnaround.departureSeconds) }}</dd>
				</div>
			</dl>
			<p v-if="shown.trafficEnabled">Дополнительное время движения из-за трафика: +{{ elapsedLabel(shown.trafficDelaySeconds) }}.</p>
			<p>Светофоры и их фазы симулируются.</p>
			<div class="simulation-preview__controls">
				<ElButton type="primary" size="small" native-type="button" :disabled="replanning || trafficLoading" @click="togglePlayback">
					{{ playing ? 'Пауза' : finished ? 'Повторить рейс' : 'Запустить автобус' }}
				</ElButton>
				<ElButton size="small" native-type="button" :disabled="!elapsed || trafficLoading" @click="resetPlayback">Сначала</ElButton>
				<label v-if="fleet.length > 1">Автобус
					<select v-model.number="shownBus">
						<option v-for="(_, index) in fleet" :key="index" :value="index">№{{ index + 1 }} · старт {{ tripClock(plan.departureAt, index * intervalSeconds) }}</option>
					</select>
				</label>
				<label>Скорость
					<select v-model.number="rate">
						<option v-for="speed in [1, 10, 30, 60]" :key="speed" :value="speed">×{{ speed }}</option>
					</select>
				</label>
			</div>
			<div class="simulation-closures">
				<div class="simulation-closures__actions">
					<ElButton size="small" native-type="button" :type="placingClosure ? 'danger' : 'default'"
						:disabled="finished || replanning || trafficLoading" @click="placingClosure = !placingClosure">
						{{ placingClosure ? 'Отменить' : 'Поставить аварию' }}
					</ElButton>
					<span v-if="replanning" role="status">Перестраиваем маршрут…</span>
				</div>
				<p v-if="placingClosure" role="status">Нажмите на дорогу на карте: участок будет перекрыт с текущего момента.</p>
				<p v-if="detourError" class="simulation-error" role="alert">{{ detourError }}</p>
				<ul v-if="closures.length" aria-label="Перекрытия">
					<li v-for="closure in closures" :key="closure.index">
						<span>⛔ {{ closure.roadName || 'Дорога без названия' }} · с {{ tripClock(plan.departureAt, closure.fromSeconds) }}</span>
						<ElButton link type="primary" size="small" native-type="button" :disabled="replanning || trafficLoading || finished"
							@click="reopenRoad(closure.index)">Снять</ElButton>
					</li>
				</ul>
				<p v-if="plan.detours.length || plan.skippedStops.length">
					Объезды: {{ plan.detours.map(detourCost).join('; ') || 'нет' }}<template v-if="plan.skippedStops.length">
					· пропущено остановок: {{ plan.skippedStops.length }}</template>
				</p>
			</div>
			<progress :value="elapsed" :max="tripEnd" aria-label="Время движения автобуса"></progress>
			<p><time>{{ tripClock(plan.departureAt, elapsed) }}</time><template v-if="finished"> · Рейс завершён</template><template v-else-if="nextStop"> · Далее {{ nextStop.name }}</template></p>
		</section>

	</MapWorkspace>
</template>
