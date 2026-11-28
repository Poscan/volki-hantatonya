const local = new Intl.DateTimeFormat('en-GB', {
	timeZone: 'Asia/Yekaterinburg', weekday: 'short',
	hour: '2-digit', minute: '2-digit', second: '2-digit', hourCycle: 'h23',
});

export function trafficClock(epochSeconds) {
	const parts = Object.fromEntries(local.formatToParts(epochSeconds * 1000).map(({ type, value }) => [type, value]));
	const seconds = Number(parts.hour) * 3600 + Number(parts.minute) * 60 + Number(parts.second);
	return {
		label: parts.hour + ':' + parts.minute,
		slot: Math.floor(seconds / 1800),
		mix: (seconds % 1800) / 1800,
		weekend: parts.weekday === 'Sat' || parts.weekday === 'Sun',
		nextWeekend: parts.weekday === 'Fri' || parts.weekday === 'Sat',
	};
}

export function trafficLevel(profile, clock, influence) {
	const day = (weekend) => weekend ? profile.weekend : profile.weekday;
	const current = day(clock.weekend)[clock.slot];
	const next = clock.slot === 47 ? day(clock.nextWeekend)[0] : day(clock.weekend)[clock.slot + 1];
	const raw = current.speed_factor + (next.speed_factor - current.speed_factor) * clock.mix;
	return {
		factor: Math.max(.05, 1 - (1 - raw) * influence),
		load: current.load_ratio + (next.load_ratio - current.load_ratio) * clock.mix,
	};
}

export const trafficColors = ['#2db784', '#eea324', '#dc4e58'];
export function trafficColor(factor) {
	return trafficColors[factor >= .98 ? 0 : factor >= .90 ? 1 : 2];
}
