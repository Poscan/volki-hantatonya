import assert from 'node:assert/strict';
import test from 'node:test';
import { fleetProgress, tripProgress } from './simulation-stats.js';

const first = {
	durationSeconds: 120,
	stops: [{ seconds: 0 }, { seconds: 50 }, { seconds: 120 }],
	path: [
		{ seconds: 0, distanceM: 0, trafficDelaySeconds: 0 },
		{ seconds: 120, distanceM: 1200, trafficDelaySeconds: 12 },
	],
	signalWaits: [{ fromSeconds: 20, toSeconds: 40 }],
};
const second = {
	durationSeconds: 150,
	stops: [{ seconds: 0 }, { seconds: 150 }],
	path: [
		{ seconds: 0, distanceM: 0, trafficDelaySeconds: 0 },
		{ seconds: 150, distanceM: 1500, trafficDelaySeconds: 60 },
	],
	signalWaits: [{ fromSeconds: 10, toSeconds: 60 }],
};

test('fleet averages add each bus at its own departure', () => {
	const fleet = [first, second];
	assert.deepEqual(fleetProgress(fleet, 50, 60), { ...tripProgress(first, 50), count: 1 });
	assert.equal(fleetProgress(fleet, 60, 60).count, 2);
	assert.deepEqual(fleetProgress(fleet, 90, 60), {
		count: 2, elapsed: 60, visited: 1.5, stops: 2.5, distanceM: 600, trafficDelaySeconds: 10.5, signalWaitSeconds: 20,
	});
});

test('finished buses contribute their final totals while later buses are still on the road', () => {
	const fleet = [first, second];
	assert.deepEqual(fleetProgress(fleet, 180, 60), {
		count: 2, elapsed: 120, visited: 2, stops: 2.5, distanceM: 1200, trafficDelaySeconds: 30, signalWaitSeconds: 35,
	});
	assert.deepEqual(fleetProgress(fleet, 210, 60), {
		count: 2, elapsed: 135, visited: 2.5, stops: 2.5, distanceM: 1350, trafficDelaySeconds: 36, signalWaitSeconds: 35,
	});
});
