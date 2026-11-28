const { computed, nextTick, reactive, ref } = Vue;

const eventKinds = [
	['delay', 'Задержка'], ['early', 'Разгон'], ['traffic', 'Пробка'], ['gps_noise', 'Шум GPS'],
	['gps_spike', 'Выброс GPS'], ['gps_gap', 'Пропадание GPS'], ['deviation', 'Объезд'],
];
const intensities = {
	early: ['Множитель скорости (2)', 1.01, 4],
	traffic: ['Множитель скорости (0,5)', 0.1, 0.99],
	gps_noise: ['Максимальное смещение, м (20)', 1, 1000],
	gps_spike: ['Смещение точки, м (400)', 1, 1000],
	deviation: ['Удаление, которое нужно превысить, м (125)', 1, 1000],
};
const ruleFields = [
	['thresholdM', 'Отклонение от маршрута, м (100)', undefined, 'any'],
	['minDeviationSeconds', 'Длительность схода, с (10)', 9223372036, '1'],
	['earlySeconds', 'Опережение, с (30)', 9223372036, '1'],
	['lateSeconds', 'Опоздание, с (60)', 9223372036, '1'],
	['minStopFraction', 'Доля посещённых остановок (1)', 1, 'any'],
];

const settings = reactive({
	count: 100, speed: 600, routeIds: [], mode: 'interval', start: '2026-01-01T08:00', interval: 0,
	schedule: '', scenario: 'standard', signals: false, randomGPS: false, seed: '42',
	rules: {}, events: [],
});
let nextEventId = 0;

function localDeparture(value) {
	const local = value.replace(' ', 'T');
	if (!/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}(?::\d{2})?$/.test(local)) return null;
	const full = local.length === 16 ? local + ':00' : local;
	const parsed = new Date(full + 'Z');
	if (!Number.isFinite(+parsed) || parsed.toISOString().slice(0, 19) !== full ||
		parsed.getUTCFullYear() < 1 || parsed.getUTCFullYear() > 9998) return null;
	return full + '+05:00';
}

function parseTripNumbers(value, count) {
	const trips = new Set();
	for (const group of value.split(',')) {
		const range = /^(\d+)(?:\s*[-–]\s*(\d+))?$/.exec(group.trim());
		if (!range) return null;
		const first = Number(range[1]), last = Number(range[2] ?? range[1]);
		if (first < 1 || last > count || first > last) return null;
		for (let trip = first; trip <= last; trip++) {
			if (trips.has(trip)) return null;
			trips.add(trip);
		}
	}
	return [...trips];
}

export default {
	props: {
		routes: { type: Array, required: true },
		running: { type: Boolean, default: false },
	},
	emits: ['start'],
	setup(props, { emit }) {
		const custom = computed(() => settings.scenario === 'custom');
		const intervalMax = computed(() => Math.floor(86400 / Math.max(1, settings.count - 1)));
		const validation = ref('');
		const eventInputs = new Map();
		const addControl = ref();

		async function addEvent() {
			const id = ++nextEventId;
			settings.events.push({ id, trips: '', kind: 'delay', at: 0, duration: '', intensity: '' });
			await nextTick();
			eventInputs.get(id)?.focus();
		}

		async function removeEvent(index) {
			settings.events.splice(index, 1);
			await nextTick();
			const next = settings.events[index] ?? settings.events.at(-1);
			(eventInputs.get(next?.id) ?? addControl.value)?.focus();
		}

		function eventInput(id, element) {
			if (element) eventInputs.set(id, element);
			else eventInputs.delete(id);
		}

		function reject(message) {
			validation.value = message;
		}

		function start(event) {
			const { count, speed, routeIds } = settings;
			const launch = { count, speed, routeIds: [...routeIds] };
			const params = new URLSearchParams({ count, speed });
			for (const id of routeIds) params.append('route_id', id);
			if (settings.mode === 'schedule') {
				const departures = settings.schedule.trim().split(/\r?\n/).map((line) => localDeparture(line.trim()));
				const times = departures.map(Date.parse);
				if (departures.length !== count || departures.some((value) => !value) ||
					Math.max(...times) - Math.min(...times) > 86400000) {
					reject('Укажите время выезда для каждого автобуса. Размах расписания — до 24 часов.');
					event.currentTarget.elements.namedItem('departureSchedule')?.focus();
					return;
				}
				for (const departure of departures) params.append('departure', departure);
				launch.departures = departures;
			} else {
				const departure = localDeparture(settings.start);
				if (!departure) {
					reject('Укажите дату первого выезда с годом от 1 до 9998.');
					event.currentTarget.elements.namedItem('firstDeparture')?.focus();
					return;
				}
				params.set('start_at', departure);
				params.set('start_interval_s', settings.interval);
				launch.startAt = departure;
				launch.startIntervalSeconds = settings.interval;
			}
			let seed;
			if (custom.value || settings.randomGPS) {
				if (!/^\d{1,20}$/.test(settings.seed) || BigInt(settings.seed) > 18446744073709551615n) {
					reject('Укажите seed от 0 до 18446744073709551615.');
					event.currentTarget.elements.namedItem('seed')?.focus();
					return;
				}
				seed = BigInt(settings.seed);
			}
			validation.value = '';
			if (!custom.value) {
				if (settings.randomGPS) params.set('gps_gap_seed', seed.toString());
				emit('start', { params });
				return;
			}
			const events = [];
			for (const entry of settings.events) {
				const trips = parseTripNumbers(entry.trips, count);
				if (!trips) {
					reject('Укажите номера рейсов от 1 до ' + count + ' без повторов, в порядке возрастания внутри диапазона.');
					eventInputs.get(entry.id)?.focus();
					return;
				}
				const item = { trips, kind: entry.kind, atSeconds: entry.at };
				if (entry.kind !== 'gps_spike') item.durationSeconds = entry.duration;
				if (intensities[entry.kind] && entry.intensity !== '') item.intensity = entry.intensity;
				events.push(item);
			}
			const rules = {};
			for (const [key] of ruleFields) {
				if (typeof settings.rules[key] === 'number') rules[key] = settings.rules[key];
			}
			const input = { ...launch, trafficSignals: settings.signals, randomGPSGaps: settings.randomGPS, events, rules };
			// Preserve all uint64 values when encoding the POST body.
			const body = '{"seed":' + seed.toString() + ',' + JSON.stringify(input).slice(1);
			emit('start', { options: { method: 'POST', headers: { 'Content-Type': 'application/json' }, body },
				useTrafficSignals: settings.signals });
		}

		return { settings, custom, intervalMax, validation, eventKinds, intensities, ruleFields, addControl,
			addEvent, removeEvent, eventInput, start };
	},
	template: `
		<form id="trip-live-form" @submit.prevent="start" @input="validation = ''">
			<div class="trip__fields">
				<label>Автобусов <input id="trip-live-count" v-model.number="settings.count" type="number" min="1" max="100" required></label>
				<label>Ускорение, × <input id="trip-live-speed" v-model.number="settings.speed" type="number" min="1" max="1000" required></label>
			</div>
			<label>Маршруты
				<select id="trip-live-routes" v-model="settings.routeIds" multiple size="5" aria-describedby="trip-live-route-hint">
					<option v-for="route in routes" :value="route.id" :key="route.id">№ {{ route.number }} · {{ route.name }}</option>
				</select>
			</label>
			<p id="trip-live-route-hint">Без выбора используются все доступные маршруты по очереди.</p>
			<label>Выезд
				<select id="trip-live-mode" v-model="settings.mode">
					<option value="interval">Через равные интервалы</option>
					<option value="schedule">По расписанию</option>
				</select>
			</label>
			<div v-if="settings.mode === 'interval'" class="trip__fields">
				<label>Первый выезд (Сургут)
					<input id="trip-live-start" name="firstDeparture" v-model="settings.start" type="datetime-local" step="1" required>
				</label>
				<label>Интервал, с <input id="trip-live-interval" v-model.number="settings.interval" type="number" min="0" :max="intervalMax" required></label>
			</div>
			<label v-else>Расписание (Сургут)
				<textarea id="trip-live-schedule" name="departureSchedule" v-model="settings.schedule" rows="4" placeholder="2026-01-01 08:00" aria-describedby="trip-live-schedule-hint" required></textarea>
				<span id="trip-live-schedule-hint">По одной строке на автобус. Формат ГГГГ-ММ-ДД ЧЧ:ММ. Размах до 24 часов.</span>
			</label>
			<label>Сценарий
				<select id="trip-live-scenario" v-model="settings.scenario">
					<option value="standard">Стандартный</option>
					<option value="custom">Настраиваемый</option>
				</select>
			</label>
			<label v-if="custom" class="trip__toggle">
				<input id="trip-live-traffic-signals" type="checkbox" v-model="settings.signals">
				<span>Учитывать светофоры в движении и расписании</span>
			</label>
			<label class="trip__toggle">
				<input id="trip-live-random-gps" type="checkbox" v-model="settings.randomGPS">
				<span>Случайное пропадание GPS</span>
			</label>
			<label v-if="custom || settings.randomGPS">Seed
				<input id="trip-live-gps-seed" name="seed" v-model="settings.seed" type="text" inputmode="numeric" pattern="[0-9]{1,20}" required>
			</label>
			<fieldset v-if="custom" id="trip-live-rules" class="trip__fieldset">
				<legend>Правила зачёта</legend>
				<p>Пустое поле сохраняет допуск по умолчанию, указанный в скобках.</p>
				<div class="trip__fields">
					<label v-for="[key, label, max, step] in ruleFields" :key="key">{{ label }}
						<input v-model.number="settings.rules[key]" :name="key" type="number" min="0" :max="max" :step="step">
					</label>
				</div>
			</fieldset>
			<fieldset v-if="custom" id="trip-live-events" class="trip__fieldset">
				<legend>События по рейсам</legend>
				<p id="trip-live-events-hint">Укажите номера рейсов через запятую или диапазоном, например 1, 3–5. Время от выезда задаётся с шагом 5 секунд без учёта светофоров.</p>
				<div id="trip-live-event-list">
					<fieldset v-for="(entry, index) in settings.events" :key="entry.id" class="trip__fieldset trip__event">
						<legend>Событие {{ index + 1 }}</legend>
						<label>Номера рейсов
							<input :ref="element => eventInput(entry.id, element)" v-model="entry.trips" name="trips" aria-describedby="trip-live-events-hint" required>
						</label>
						<label>Тип события
							<select v-model="entry.kind" name="kind" @change="entry.intensity = ''">
								<option v-for="[value, label] in eventKinds" :key="value" :value="value">{{ label }}</option>
							</select>
						</label>
						<div class="trip__fields">
							<label>Начало, с
								<input v-model.number="entry.at" name="atSeconds" type="number" min="0" max="86400" step="5" required>
							</label>
							<label v-if="entry.kind !== 'gps_spike'">Длительность, с
								<input v-model.number="entry.duration" name="durationSeconds" type="number" :min="entry.kind === 'deviation' ? 10 : 5" max="86400" step="5" required>
							</label>
						</div>
						<label v-if="intensities[entry.kind]">{{ intensities[entry.kind][0] }}
							<input v-model.number="entry.intensity" name="intensity" type="number" :min="intensities[entry.kind][1]" :max="intensities[entry.kind][2]" step="any">
						</label>
						<button class="link-btn" type="button" @click="removeEvent(index)">Удалить событие</button>
					</fieldset>
				</div>
				<button id="trip-live-add-event" ref="addControl" class="link-btn" type="button" @click="addEvent">Добавить событие</button>
			</fieldset>
			<p v-if="validation" role="alert">{{ validation }}</p>
			<button id="trip-live-run" class="trip__run" type="submit" :disabled="!routes.length">{{ running ? 'Начать новый прогон' : 'Запустить прогон' }}</button>
		</form>
	`,
};
