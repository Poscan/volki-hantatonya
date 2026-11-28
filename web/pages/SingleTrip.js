import AssessmentMap from '../components/AssessmentMap.js';
import TripReport from '../components/TripReport.js';
import { useTrackMatch } from '../shared/track-match.js';

const { onMounted, onUnmounted, ref, shallowRef } = Vue;
const routes = shallowRef([]);
const routeId = ref('');
const scenario = ref('incidents');
const threshold = ref(100);
const trip = shallowRef(null);

export default {
	components: { AssessmentMap, TripReport },
	template: `
		<div class="single-trip-page">
			<header class="page-heading">
				<h1>Проверка одного рейса</h1>
			</header>

			<div class="workspace">
				<AssessmentMap :trip="trip" :focus="focusPoint" :match="matched" :replay-at="replayAt" />

				<div class="workspace-sidebar">
					<section class="card single-trip-controls" aria-labelledby="single-trip-controls-title">
						<h2 id="single-trip-controls-title">Параметры рейса</h2>
						<form class="single-trip-form" @submit.prevent="checkTrip">
							<label>Маршрут
								<select v-model="routeId" required :disabled="routesLoading || !routes.length">
									<option v-for="route in routes" :key="route.id" :value="route.id">
										№ {{ route.number }} · {{ route.name }}
									</option>
								</select>
							</label>
							<label>Сценарий
								<select v-model="scenario">
									<option value="incidents">С нарушениями</option>
									<option value="normal">По расписанию</option>
								</select>
							</label>
							<label>Допуск от маршрута, м
								<input v-model.number="threshold" type="number" min="25" max="250" required>
							</label>
							<button type="submit" class="primary-button" :disabled="tripLoading || !routeId">
								{{ tripLoading ? 'Проверяем рейс…' : 'Проверить рейс' }}
							</button>
						</form>
						<p v-if="routesLoading && !routes.length" role="status">Загружаем маршруты…</p>
						<p v-else-if="routesError" role="alert">{{ routesError }}
							<button type="button" class="link-btn" @click="loadRoutes">Повторить</button>
						</p>
						<p v-else-if="!routes.length" role="status">Доступных маршрутов нет.</p>
						<p v-if="tripError" role="alert">{{ tripError }}</p>
					</section>

					<section v-if="trip" class="card single-trip-result" aria-labelledby="single-trip-result-title">
						<h2 id="single-trip-result-title">Результат проверки</h2>
						<div class="trip__actions">
							<button type="button" class="link-btn" :disabled="trip.telemetry.length < 2" @click="toggleReplay">
								{{ playing ? 'Остановить воспроизведение' : 'Проиграть трек' }}
							</button>
							<button type="button" class="link-btn" :disabled="matchBusy || trip.telemetry.length < 2"
								:aria-pressed="matchVisible" @click="toggleRoadTrack">
								{{ matchVisible ? 'Скрыть трек по дорогам' : 'Показать трек по дорогам' }}
							</button>
							<button type="button" class="link-btn" @click="downloadResult">Скачать JSON</button>
						</div>
						<p v-if="matchStatus" role="status">{{ matchStatus }}</p>
						<TripReport :trip="trip" @focus="focus" />
					</section>
				</div>
			</div>
		</div>
	`,
	setup() {
		const routesLoading = ref(true);
		const routesError = ref('');
		const tripLoading = ref(false);
		const tripError = ref('');
		const focusPoint = shallowRef(null);
		const replayAt = ref(null);
		const playing = ref(false);
		const { matched, matchStatus, matchVisible, matchBusy, toggleMatch } = useTrackMatch(trip);
		let routesRequest;
		let tripRequest;
		let animation;

		async function loadRoutes() {
			routesRequest?.abort();
			const controller = new AbortController();
			routesRequest = controller;
			routesLoading.value = true;
			routesError.value = '';
			try {
				const response = await fetch('/api/v1/routes', { signal: controller.signal });
				if (!response.ok) throw new Error();
				const data = await response.json();
				if (controller.signal.aborted) return;
				routes.value = data.routes ?? [];
				if (!routes.value.some((route) => route.id === routeId.value)) {
					routeId.value = routes.value[0]?.id ?? '';
				}
			} catch {
				if (!controller.signal.aborted) routesError.value = 'Не удалось загрузить маршруты.';
			} finally {
				if (routesRequest === controller) {
					routesLoading.value = false;
					routesRequest = undefined;
				}
			}
		}

		async function checkTrip() {
			if (!routeId.value || tripLoading.value) return;
			const params = new URLSearchParams({
				route_id: routeId.value,
				scenario: scenario.value,
				threshold_m: String(threshold.value),
			});
			const controller = new AbortController();
			tripRequest = controller;
			tripLoading.value = true;
			tripError.value = '';
			stopReplay();
			try {
				const response = await fetch('/api/v1/demo/trip?' + params, { signal: controller.signal });
				if (!response.ok) throw new Error((await response.text()).trim());
				const checked = await response.json();
				if (controller.signal.aborted) return;
				focusPoint.value = null;
				trip.value = checked;
			} catch (error) {
				if (!controller.signal.aborted) {
					const reason = error.message?.trim();
					tripError.value = reason ? 'Ошибка проверки · ' + reason : 'Не удалось проверить рейс.';
				}
			} finally {
				if (tripRequest === controller) {
					tripRequest = undefined;
					tripLoading.value = false;
				}
			}
		}

		function stopReplay() {
			cancelAnimationFrame(animation);
			playing.value = false;
			replayAt.value = null;
		}

		function toggleReplay() {
			if (playing.value) {
				stopReplay();
				return;
			}
			const samples = trip.value?.telemetry;
			if (!samples || samples.length < 2) return;
			const start = Date.parse(samples[0].at);
			const duration = Date.parse(samples.at(-1).at) - start;
			const started = performance.now();
			replayAt.value = start;
			playing.value = true;
			function animate(now) {
				const elapsed = Math.min(1, (now - started) / 20000);
				replayAt.value = start + duration * elapsed;
				if (elapsed < 1) animation = requestAnimationFrame(animate);
				else playing.value = false;
			}
			animation = requestAnimationFrame(animate);
		}

		function focus(point) {
			focusPoint.value = { ...point };
		}

		function toggleRoadTrack() {
			stopReplay();
			toggleMatch();
		}

		function downloadResult() {
			if (!trip.value) return;
			const url = URL.createObjectURL(new Blob([JSON.stringify(trip.value)], { type: 'application/json' }));
			const link = document.createElement('a');
			link.href = url;
			link.download = trip.value.id + '.json';
			link.click();
			setTimeout(() => URL.revokeObjectURL(url), 1000);
		}

		onMounted(loadRoutes);
		onUnmounted(() => {
			routesRequest?.abort();
			tripRequest?.abort();
			stopReplay();
		});

		return {
			routes, routeId, scenario, threshold, trip, routesLoading, routesError, tripLoading, tripError,
			focusPoint, replayAt, playing, matched, matchStatus, matchVisible, matchBusy,
			loadRoutes, checkTrip, toggleReplay, toggleRoadTrack, focus, downloadResult,
		};
	},
};
