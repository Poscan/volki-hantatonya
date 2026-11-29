import { timelinePoint } from './simulation-timeline.js';

export function tripProgress(plan, seconds) {
	const elapsed = Math.max(0, Math.min(seconds, plan.durationSeconds));
	const movement = timelinePoint(plan.path, elapsed);
	return {
		visited: seconds < 0 ? 0 : plan.stops.filter((stop) => stop.seconds <= elapsed).length,
		stops: plan.stops.length,
		elapsed,
		distanceM: movement?.distanceM ?? 0,
		trafficDelaySeconds: movement?.trafficDelaySeconds ?? 0,
		signalWaitSeconds: plan.signalWaits.reduce((total, wait) =>
			total + Math.max(0, Math.min(elapsed, wait.toSeconds) - wait.fromSeconds), 0),
	};
}

export function fleetProgress(fleet, elapsed, intervalSeconds) {
	const totals = { visited: 0, stops: 0, elapsed: 0, distanceM: 0, trafficDelaySeconds: 0, signalWaitSeconds: 0 };
	const keys = Object.keys(totals);
	let count = 0;
	for (const [index, plan] of fleet.entries()) {
		const seconds = elapsed - index * intervalSeconds;
		if (seconds < 0) continue;
		const progress = tripProgress(plan, seconds);
		for (const key of keys) totals[key] += progress[key];
		count++;
	}
	for (const key of keys) totals[key] /= count || 1;
	return { ...totals, count };
}
