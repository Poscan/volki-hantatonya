import { localDateTime } from '../shared/format.js';

const { onMounted, onUnmounted, ref, shallowRef } = Vue;

function formatDate(value) {
	return value ? localDateTime.format(new Date(value)) : '—';
}

const exportUrl = (id, format) => '/api/v1/demo/runs/' + encodeURIComponent(id) + '/export?format=' + format;

export default {
	template: `
		<div class="history-page">
			<header class="page-heading">
				<h1>История прогонов</h1>
			</header>
			<section class="card history-runs" aria-labelledby="history-runs-title">
				<div class="history-runs-header">
					<h2 id="history-runs-title">Завершённые прогоны</h2>
					<button v-if="runs.length" type="button" class="link-btn" :disabled="loading" @click="loadRuns">
						Обновить
					</button>
				</div>
				<p v-if="loading" role="status">Загружаем историю…</p>
				<p v-else-if="error" role="alert">{{ error }}
					<button type="button" class="link-btn" @click="loadRuns">Повторить</button>
				</p>
				<p v-else-if="!runs.length" role="status">
					Сохранённых прогонов пока нет. <RouterLink :to="{ name: 'fleet' }">Запустить прогон</RouterLink>
				</p>
				<div v-if="runs.length" class="history-table-wrapper">
					<table class="history-table">
						<thead>
							<tr>
								<th scope="col">Прогон</th>
								<th scope="col">Завершён по времени Сургута</th>
								<th scope="col">Рейсов</th>
								<th scope="col">Отчёт и выгрузка</th>
							</tr>
						</thead>
						<tbody>
							<tr v-for="run in runs" :key="run.id">
								<th scope="row"><code>{{ run.id }}</code></th>
								<td><time :datetime="run.completedAt">{{ formatDate(run.completedAt) }}</time></td>
								<td>{{ run.tripCount }}</td>
								<td>
									<div class="history-actions">
										<RouterLink :to="{ name: 'archive', params: { runId: run.id } }"
											:aria-label="'Открыть прогон ' + run.id">Открыть</RouterLink>
										<a :href="exportUrl(run.id, 'json')" :aria-label="'Скачать JSON прогона ' + run.id">JSON</a>
										<a :href="exportUrl(run.id, 'csv')" :aria-label="'Скачать CSV прогона ' + run.id">CSV</a>
									</div>
								</td>
							</tr>
						</tbody>
					</table>
				</div>
			</section>
		</div>
	`,
	setup() {
		const runs = shallowRef([]);
		const loading = ref(true);
		const error = ref('');
		let request;

		async function loadRuns() {
			request?.abort();
			const controller = new AbortController();
			request = controller;
			loading.value = true;
			error.value = '';
			try {
				const response = await fetch('/api/v1/demo/runs', { signal: controller.signal });
				if (!response.ok) throw new Error();
				const data = await response.json();
				if (!controller.signal.aborted) runs.value = data.runs ?? [];
			} catch {
				if (!controller.signal.aborted) error.value = 'Не удалось загрузить историю прогонов.';
			} finally {
				if (request === controller) {
					request = undefined;
					loading.value = false;
				}
			}
		}

		onMounted(loadRuns);
		onUnmounted(() => request?.abort());

		return { runs, loading, error, exportUrl, formatDate, loadRuns };
	},
};
