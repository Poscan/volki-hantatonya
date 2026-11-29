import assert from 'node:assert/strict';
import test from 'node:test';
import { buildTripAnalytics, tripAnalyticsExport } from './trip-analytics.js';

test('export carries the full-trip detector comparison and the applied chart threshold', () => {
	const event = {
		kind: 'gps_loss',
		from: '2026-11-28T12:02:00Z', to: '2026-11-28T12:03:00Z',
		fromDistanceM: 100, toDistanceM: 400,
	};
	const gap = { from: '2026-11-28T12:01:55Z', to: '2026-11-28T12:03:05Z', fromIndex: 10, toIndex: 11 };
	const trip = {
		plannedEvents: [event],
		report: { thresholdM: 200, deviations: [], gaps: [gap], visited: 0 },
	};
	const result = buildTripAnalytics(trip, {
		start: Date.parse('2026-11-28T12:00:00Z'), end: Date.parse('2026-11-28T12:01:00Z'),
	});
	const verdict = { passed: false };
	const data = tripAnalyticsExport(result, verdict);
	assert.deepEqual(data.plannedEvents, [event]);
	assert.deepEqual(data.gaps, [gap]);
	assert.deepEqual(data.plannedEventChecks, result.plannedEventChecks);
	assert.equal(data.plannedEventChecks[0].ok, true);
	assert.equal(data.rules.plannedEventMatchMarginSeconds, 30);
	assert.equal(data.rules.thresholdM, 200);
	assert.equal(data.charts[1].lines[0].value, 200);
	assert.deepEqual(data.verdict, verdict);
});
