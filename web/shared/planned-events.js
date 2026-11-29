import { clock, durationText, kilometers, problemLabels, wholeMeters } from './format.js';

const metersInKilometer = 1000;
export const plannedEventMatchMarginSeconds = 30;
const matchMarginMs = plannedEventMatchMarginSeconds * 1000;

const period = (from, to) => ({ start: Date.parse(from), end: Date.parse(to) });
const overlaps = (a, b) => a.start <= b.end + matchMarginMs && b.start <= a.end + matchMarginMs;
const timeText = ({ start, end }) => start === end ? clock(start) : clock(start) + ' - ' + clock(end);

function foundDeviations(trip) {
	return (trip.report.deviations ?? [])
		.filter((event) => event.startedAt && event.endedAt)
		.map((event) => ({ ...period(event.startedAt, event.endedAt), event }));
}

function foundGaps(trip) {
	return (trip.report.gaps ?? []).map((gap) => period(gap.from, gap.to));
}

function placeText(event) {
	const parts = [];
	if (event.kind !== 'gps_noise') {
		const from = kilometers.format(event.fromDistanceM / metersInKilometer);
		const to = kilometers.format(event.toDistanceM / metersInKilometer);
		parts.push(from === to ? from + ' км' : from + ' - ' + to + ' км');
	}
	if (event.street) parts.push(event.street);
	if (event.skippedStops?.length) parts.push('пропуск: ' + event.skippedStops.join(', '));
	return parts.join(' · ') || 'весь рейс';
}

function deviationText(found) {
	return found.map(({ event }) => timeText(period(event.startedAt, event.endedAt)) + ', ' +
		wholeMeters.format(event.maxDistanceM) + ' м').join('; ');
}

function detourCheck(planned, deviations, gaps) {
	const found = deviations.filter((deviation) => overlaps(deviation, planned));
	if (found.length) return { ok: true, result: 'Найден сход: ' + deviationText(found) };
	const hidden = gaps.some((gap) => overlaps(gap, planned));
	return { ok: false, result: hidden ? 'Не найден: объезд пришёлся на пропажу GPS' : 'Не найден' };
}

function lossCheck(planned, gaps) {
	const found = gaps.filter((gap) => overlaps(gap, planned));
	if (!found.length) return { ok: false, result: 'Разрыв не найден' };
	return { ok: true, result: 'Найден разрыв: ' + found.map(timeText).join('; ') };
}

function spikeCheck(planned, deviations) {
	const found = deviations.filter((deviation) => overlaps(deviation, planned));
	if (found.length) return { ok: false, result: 'Ложный сход: ' + deviationText(found) };
	return { ok: true, result: 'Отфильтрован, схода нет' };
}

function noiseCheck(trip, deviations) {
	const detours = (trip.plannedEvents ?? []).filter((event) => event.kind === 'road_detour')
		.map((event) => period(event.from, event.to));
	const falseDeviations = deviations.filter((deviation) => !detours.some((detour) => overlaps(deviation, detour)));
	if (falseDeviations.length) return { ok: false, result: 'Ложные сходы: ' + deviationText(falseDeviations) };
	return { ok: true, result: 'Ложных сходов нет' };
}

function expectedText(event) {
	switch (event.kind) {
	case 'road_detour': return 'сход до ' + wholeMeters.format(event.maxDistanceM) + ' м';
	case 'gps_loss': return 'разрыв ' + durationText((Date.parse(event.to) - Date.parse(event.from)) / 1000);
	case 'gps_spike': return 'одна точка в ' + wholeMeters.format(event.maxDistanceM) + ' м, схода быть не должно';
	case 'gps_noise': return 'дрожание до ' + wholeMeters.format(event.maxDistanceM) + ' м, схода быть не должно';
	default: return '';
	}
}

function eventCheck(trip, event, deviations, gaps) {
	const planned = period(event.from, event.to);
	switch (event.kind) {
	case 'road_detour': return detourCheck(planned, deviations, gaps);
	case 'gps_loss': return lossCheck(planned, gaps);
	case 'gps_spike': return spikeCheck(planned, deviations);
	case 'gps_noise': return noiseCheck(trip, deviations);
	default: return { ok: null, result: '' };
	}
}

export function plannedEventChecks(trip) {
	const deviations = foundDeviations(trip);
	const gaps = foundGaps(trip);
	return (trip.plannedEvents ?? []).map((event) => ({
		kind: problemLabels[event.kind] ?? event.kind,
		time: event.kind === 'gps_noise' ? 'весь рейс' : timeText(period(event.from, event.to)),
		place: placeText(event),
		expected: expectedText(event),
		...eventCheck(trip, event, deviations, gaps),
	}));
}
