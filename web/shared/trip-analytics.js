const surgutOffset = '+05:00';
const surgutOffsetMs = 5 * 60 * 60 * 1000;

export function parsePeriod(from, to) {
	const start = from ? Date.parse(from + surgutOffset) : NaN;
	const end = to ? Date.parse(to + surgutOffset) : NaN;
	return Number.isFinite(start) && Number.isFinite(end) && start <= end ? { start, end } : null;
}

export function tripPeriod(trip) {
	const start = Date.parse(trip.startedAt);
	const end = Date.parse(trip.finishedAt ?? trip.observedAt);
	const inputValue = (time) => new Date(time + surgutOffsetMs).toISOString().slice(0, 19);
	return {
		from: inputValue(Math.floor(start / 1000) * 1000),
		to: inputValue(Math.ceil(end / 1000) * 1000),
	};
}

export function buildTripAnalytics(trip, { start, end }) {
	const { report } = trip;
	const inPeriod = (value) => {
		const time = Date.parse(value);
		return time >= start && time <= end;
	};
	const allStops = report.stops ?? [];
	const plannedStops = allStops.filter((stop) => inPeriod(stop.planned));
	const stops = allStops.filter((stop) => inPeriod(stop.planned) || inPeriod(stop.actual));
	const visited = plannedStops.filter((stop) => inPeriod(stop.actual)).length;
	const deviations = report.deviations.map((event) => ({
		...event,
		inPeriod: event.startedAt && event.endedAt
			? Date.parse(event.startedAt) <= end && Date.parse(event.endedAt) >= start
			: null,
	}));
	const lastPlannedStop = allStops.at(-1)?.planned;
	const lastActualStop = allStops.findLast((stop) => stop.actual)?.actual;

	return {
		trip, start, end, stops, deviations, lastPlannedStop, lastActualStop,
		totalStops: allStops.length,
		plannedStops: plannedStops.length, visited,
		periodDeviationCount: deviations.filter((event) => event.inPeriod).length,
		earlyCount: allStops.filter((stop) => stop.status === 'early').length,
		lateCount: allStops.filter((stop) => stop.status === 'late').length,
	};
}
