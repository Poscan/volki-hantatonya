import { timelinePoint } from './simulation-timeline.js';

const distanceFormat = new Intl.NumberFormat('ru-RU', { maximumFractionDigits: 0 });

export function closureRequests(closures) {
	return closures.map(({ position, fromSeconds, toSeconds }) => ({
		lat: position.lat, lon: position.lon, fromSeconds, ...(toSeconds === undefined ? {} : { toSeconds }),
	}));
}

export function activeClosures(plan) {
	return (plan?.closures ?? []).map((closure, index) => ({ ...closure, index }))
		.filter(({ toSeconds }) => toSeconds === undefined);
}

export function pathBetween(path, fromSeconds, toSeconds) {
	const inside = path.filter(({ seconds }) => seconds > fromSeconds && seconds < toSeconds);
	return [timelinePoint(path, fromSeconds), ...inside, timelinePoint(path, toSeconds)];
}

function signed(value, unit) {
	const rounded = Math.round(value);
	return (rounded > 0 ? '+' : '') + distanceFormat.format(rounded) + ' ' + unit;
}

export function detourCost({ extraDistanceM, extraSeconds }) {
	return signed(extraDistanceM, 'м') + ', ' + signed(extraSeconds, 'с');
}

function roadLabel(closure) {
	return closure.roadName || 'дорога без названия';
}

export function detourEvents(plan) {
	const events = [];
	for (const closure of plan.closures ?? []) {
		events.push({ seconds: closure.fromSeconds, kind: 'closure', title: 'Перекрытие', note: roadLabel(closure), position: closure.roadPosition });
		if (closure.toSeconds !== undefined) {
			events.push({ seconds: closure.toSeconds, kind: 'reopen', title: 'Перекрытие снято', note: roadLabel(closure), position: closure.roadPosition });
		}
	}
	for (const detour of plan.detours ?? []) {
		const start = timelinePoint(plan.path, detour.fromSeconds);
		const end = timelinePoint(plan.path, detour.toSeconds);
		events.push({ seconds: detour.fromSeconds, kind: 'detour', title: 'Объезд', note: detourCost(detour), position: start });
		events.push({ seconds: detour.toSeconds, kind: 'return', title: 'Вернулись на маршрут', note: '', position: end });
	}
	for (const stop of plan.skippedStops ?? []) {
		events.push({ seconds: stop.seconds, kind: 'skipped', title: 'Пропущена остановка', note: stop.name, position: stop.position });
	}
	return events.sort((a, b) => a.seconds - b.seconds);
}

export function detourReport(plan, seconds) {
	const happened = ({ fromSeconds }) => fromSeconds <= seconds;
	const closures = (plan?.closures ?? []).filter(happened);
	const detours = (plan?.detours ?? []).filter(happened);
	const skippedStops = (plan?.skippedStops ?? []).filter((stop) => stop.seconds <= seconds);
	let extraDistanceM = 0;
	let extraSeconds = 0;
	for (const detour of detours) {
		extraDistanceM += detour.extraDistanceM;
		extraSeconds += detour.extraSeconds;
	}
	return { closures, detours, skippedStops, extraDistanceM, extraSeconds };
}

export function closurePeriod(plan, closure, clock) {
	const from = clock(plan.departureAt, closure.fromSeconds);
	if (closure.toSeconds === undefined) return 'с ' + from + ' до конца рейса';
	return 'с ' + from + ' до ' + clock(plan.departureAt, closure.toSeconds);
}
