const colors = {
	blue: '#7da8ff', green: '#73bf69', yellow: '#f2cc60', red: '#ff7380',
};

function stopProgress(stops, field, start, end) {
	const times = stops.map((stop) => Date.parse(stop[field])).filter(Number.isFinite).sort((a, b) => a - b);
	let count = times.filter((time) => time < start).length;
	return [
		{ time: start, value: count },
		...times.filter((time) => time >= start && time <= end).map((time) => ({ time, value: ++count })),
		{ time: end, value: count },
	];
}

export function analyticsSeries({ trip, start, end, deviations }) {
	const { report } = trip;
	const stops = report.stops ?? [];
	const telemetry = (trip.telemetry ?? []).map((point) => ({ ...point, time: Date.parse(point.at) }));
	const samples = telemetry.filter(({ time }) => time >= start && time <= end);
	const gaps = (trip.gpsOutages ?? []).map(({ start, end }) => ({
		start: Date.parse(start), end: Date.parse(end),
	}));
	const confirmed = deviations.filter((event) => event.inPeriod).map((event) => ({
		start: Date.parse(event.startedAt), end: Date.parse(event.endedAt),
	}));
	const arrivalSeries = stops.flatMap((stop) => {
		const time = Date.parse(stop.actual);
		return time >= start && time <= end ? [{
			time, value: stop.deltaSeconds, label: stop.name,
			color: stop.status === 'early' || stop.status === 'late' ? colors.red : colors.green,
		}] : [];
	}).sort((a, b) => a.time - b.time);
	const telemetryValues = (field) => samples.filter((point) => Number.isFinite(point[field]))
		.map((point) => ({ time: point.time, value: point[field], gapBefore: point.gapBefore }));
	const gapBand = { label: 'Разрыв GPS', color: colors.blue, intervals: gaps, gap: true };

	return [
		{
			title: 'Скорость автобуса', unit: 'км/ч',
			series: [{ label: 'Скорость GPS', color: colors.blue, points: telemetryValues('speedKmh') }],
			bands: [gapBand],
		},
		{
			title: 'Расстояние до маршрута', unit: 'м',
			series: [{ label: 'Расстояние по исходному GPS', color: colors.green, points: telemetryValues('distanceM') }],
			lines: [{ label: 'Допуск', value: report.thresholdM, color: colors.yellow }],
			bands: [{ label: 'Подтверждённый сход', color: colors.red, intervals: confirmed }, gapBand],
		},
		{
			title: 'Отклонение от расписания', unit: 'с',
			series: [{ label: 'Факт − план', color: colors.green, points: arrivalSeries, mode: 'points' }],
			lines: [
				{ label: 'Допуск опережения', value: -report.earlySeconds, color: colors.yellow },
				{ label: 'Допуск опоздания', value: report.lateSeconds, color: colors.red },
			],
		},
		{
			title: 'Пройденные остановки', unit: 'ост.',
			series: [
				{ label: 'По расписанию', color: colors.blue, points: stopProgress(stops, 'planned', start, end), mode: 'step' },
				{ label: 'Фактически', color: colors.green, points: stopProgress(stops, 'actual', start, end), mode: 'step' },
			],
			available: stops.length > 0, wholeNumbers: true,
		},
	];
}
