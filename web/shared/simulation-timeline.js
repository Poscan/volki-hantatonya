export function timelinePoint(path, seconds) {
	let low = 0;
	let high = path.length - 1;
	while (low < high) {
		const middle = (low + high) >> 1;
		if (path[middle].seconds < seconds) low = middle + 1;
		else high = middle;
	}
	const end = path[low];
	if (!low || end.seconds <= seconds) return end;
	const start = path[low - 1];
	const part = (seconds - start.seconds) / (end.seconds - start.seconds);
	return {
		lat: start.lat + part * (end.lat - start.lat),
		lon: start.lon + part * (end.lon - start.lon),
		distanceM: start.distanceM + part * (end.distanceM - start.distanceM),
		trafficDelaySeconds: start.trafficDelaySeconds + part * (end.trafficDelaySeconds - start.trafficDelaySeconds),
	};
}

const wholeSeconds = Math.floor;

export function elapsedLabel(value) {
	const seconds = wholeSeconds(value);
	return Math.floor(seconds / 60) + ':' + String(seconds % 60).padStart(2, '0');
}

const time = new Intl.DateTimeFormat('ru-RU', {
	timeZone: 'Asia/Yekaterinburg', hour: '2-digit', minute: '2-digit', second: '2-digit',
});

export function tripClock(departureAt, seconds) {
	return time.format(Date.parse(departureAt) + wholeSeconds(seconds) * 1000);
}
