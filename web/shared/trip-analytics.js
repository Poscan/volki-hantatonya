import { analyticsSeries } from './analytics-series.js';
import { plannedEventChecks, plannedEventMatchMarginSeconds } from './planned-events.js';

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
		plannedEventChecks: plannedEventChecks(trip),
		totalStops: allStops.length,
		plannedStops: plannedStops.length, visited,
		periodDeviationCount: deviations.filter((event) => event.inPeriod).length,
		earlyCount: allStops.filter((stop) => stop.status === 'early').length,
		lateCount: allStops.filter((stop) => stop.status === 'late').length,
	};
}

const iso = (time) => new Date(time).toISOString();

export function tripAnalyticsExport(result, verdict) {
	const {
		trip, start, end, stops, deviations, lastPlannedStop, lastActualStop,
		totalStops, plannedStops, visited, periodDeviationCount, plannedEventChecks,
	} = result;
	const percent = (count, total) => total ? count / total * 100 : null;
	const { report } = trip;

	return {
		source: 'simulation',
		period: { from: iso(start), to: iso(end), timeZone: 'Asia/Yekaterinburg' },
		trip: {
			id: trip.id, vehicleId: trip.vehicleId, plate: trip.plate,
			routeId: trip.routeId, routeNumber: trip.routeNumber,
			startedAt: trip.startedAt, finishedAt: trip.finishedAt ?? null,
			observedAt: trip.observedAt, partial: trip.partial,
		},
		timing: {
			plannedDepartureAt: trip.plannedAt ?? null,
			firstGPSAt: trip.firstObservedAt ?? null, lastGPSAt: trip.lastObservedAt ?? null,
			lastPlannedStopAt: lastPlannedStop ?? null, lastActualStopAt: lastActualStop ?? null,
		},
		visits: {
			trip: { visited: report.visited, total: totalStops, percent: percent(report.visited, totalStops) },
			period: { visited, total: plannedStops, percent: percent(visited, plannedStops) },
		},
		rules: {
			thresholdM: report.thresholdM, minDeviationSeconds: report.minDeviationSeconds,
			earlySeconds: report.earlySeconds, lateSeconds: report.lateSeconds, minStopFraction: report.minStopFraction,
			plannedEventMatchMarginSeconds,
		},
		verdict,
		stops,
		deviationCountInPeriod: periodDeviationCount,
		deviations,
		plannedEvents: trip.plannedEvents ?? [],
		plannedEventChecks,
		gaps: report.gaps ?? [],
		charts: analyticsSeries(result).map(({ series, bands, ...panel }) => ({
			...panel,
			series: series.map(({ points, ...line }) => ({
				...line,
				points: points.map(({ time, ...point }) => ({ at: iso(time), ...point })),
			})),
			bands: bands?.map(({ intervals, ...band }) => ({
				...band,
				intervals: intervals.filter((interval) => interval.end >= start && interval.start <= end)
					.map((interval) => ({ from: iso(Math.max(start, interval.start)), to: iso(Math.min(end, interval.end)) })),
			})),
		})),
	};
}
