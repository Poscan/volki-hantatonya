import { reactive } from 'vue';

export const settings = reactive({
	count: 100, speed: 600, routeIds: [], mode: 'interval', start: '2026-01-01T08:00', interval: 0,
	schedule: '', scenario: 'standard', signals: false, randomGPS: false, seed: '42',
	rules: {}, events: [],
});
let nextEventId = 0;

export function nextEventKey() {
	return ++nextEventId;
}
