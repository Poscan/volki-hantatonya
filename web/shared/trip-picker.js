import { localDay, clock, problemLabels } from './format.js';

const surgutOffsetMs = 5 * 60 * 60 * 1000;

export function tripDay(trip) {
	return new Date(Date.parse(trip.startedAt) + surgutOffsetMs).toISOString().slice(0, 10);
}

export function routeVehicles(trips) {
	const plates = new Map();
	for (const trip of trips) plates.set(trip.vehicleId, trip.plate);
	return [...plates].map(([id, plate]) => ({ id, plate }))
		.sort((a, b) => a.plate.localeCompare(b.plate, 'ru'));
}

export function vehicleDays(trips) {
	const days = new Map();
	for (const trip of trips) {
		const day = tripDay(trip);
		days.set(day, localDay.format(new Date(trip.startedAt)));
	}
	return [...days].map(([id, label]) => ({ id, label })).sort((a, b) => b.id.localeCompare(a.id));
}

export function numberedTrips(trips) {
	return [...trips]
		.sort((a, b) => Date.parse(a.startedAt) - Date.parse(b.startedAt))
		.map((trip, index) => ({ ...trip, number: index + 1, label: tripLabel(trip, index + 1) }));
}

function tripLabel(trip, number) {
	const end = trip.finishedAt ? clock(trip.finishedAt) : 'в пути';
	const parts = ['Рейс ' + number, clock(trip.startedAt) + ' - ' + end];
	if (trip.partial) parts.push('фрагмент');
	if (trip.problems?.length) parts.push(trip.problems.map((problem) => problemLabels[problem] ?? problem).join(', '));
	return parts.join(' · ');
}
