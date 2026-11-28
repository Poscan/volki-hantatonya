import { computed, onScopeDispose, ref, toRaw, watch } from 'vue';

const results = new WeakMap();
const matchMessages = {
	disabled: 'Привязка GPS на сервере отключена.',
	busy: 'OSRM занят. Повторите запрос.',
	unavailable: 'OSRM недоступен. На карте показан исходный GPS.',
	no_match: 'OSRM не нашёл подходящего пути.',
	too_large: 'GPS-трек превышает лимит привязки.',
};

export function useTrackMatch(tripRef, getRunId = () => undefined) {
	const matchResult = ref(null);
	const matchVisible = ref(false);
	const matchBusy = ref(false);
	let request;

	watch(tripRef, () => {
		request?.abort();
		request = undefined;
		matchBusy.value = false;
		const saved = tripRef.value && results.get(toRaw(tripRef.value));
		matchResult.value = saved?.result ?? null;
		matchVisible.value = saved?.visible ?? false;
	}, { immediate: true });

	onScopeDispose(() => request?.abort());

	const matched = computed(() => matchVisible.value ? matchResult.value : null);
	const matchStatus = computed(() => {
		if (matchBusy.value) return 'Привязываем GPS к дорогам…';
		const result = matchResult.value;
		if (!result?.segments?.length) return matchMessages[result?.status] ?? '';
		return 'OSRM · ' + result.matched + ' из ' + result.total + ' GPS-точек · участков: ' +
			result.segments.length + (result.status === 'partial' ? ' · частичная привязка' : '');
	});

	async function toggleMatch() {
		const trip = tripRef.value;
		if (!trip || trip.telemetry.length < 2 || matchBusy.value) return;
		const key = toRaw(trip);
		if (matchResult.value?.segments?.length) {
			matchVisible.value = !matchVisible.value;
			results.set(key, { result: matchResult.value, visible: matchVisible.value });
			return;
		}

		const controller = new AbortController();
		request = controller;
		matchBusy.value = true;
		try {
			const runId = getRunId();
			const response = runId
				? await fetch('/api/v1/demo/runs/' + encodeURIComponent(runId) + '/trips/' +
					encodeURIComponent(trip.id) + '/track-match', { signal: controller.signal })
				: await fetch('/api/v1/demo/track-match', {
					method: 'POST', signal: controller.signal, headers: { 'Content-Type': 'application/json' },
					body: JSON.stringify({ samples: trip.telemetry }),
				});
			const result = response.ok
				? await response.json()
				: { status: response.status === 413 ? 'too_large' : 'unavailable' };
			if (request !== controller) return;
			matchResult.value = result;
			matchVisible.value = Boolean(result.segments?.length);
			if (matchVisible.value) results.set(key, { result, visible: true });
		} catch {
			if (!controller.signal.aborted) matchResult.value = { status: 'unavailable' };
		} finally {
			if (request === controller) {
				request = undefined;
				matchBusy.value = false;
			}
		}
	}

	return { matched, matchStatus, matchVisible, matchBusy, toggleMatch };
}
