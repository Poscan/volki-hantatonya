import L from 'leaflet';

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

export function createRoadTrafficOverlay(map, data) {
	let pane = map.getPane('simulationTraffic');
	if (!pane) {
		pane = map.createPane('simulationTraffic');
		pane.style.zIndex = '395';
	}
	const layer = L.layerGroup().addTo(map);
	const segments = new Map();
	for (const edge of data.edges) {
		const lines = segments.get(edge.profile_id) ?? [];
		lines.push(edge.points.map(({ lat, lon }) => [lat, lon]));
		segments.set(edge.profile_id, lines);
	}
	const lines = data.profiles.map((profile) => {
		const estimated = profile.profile_id === 'synthetic_arterial';
		const line = L.polyline(segments.get(profile.profile_id), {
			pane: 'simulationTraffic', weight: 7, opacity: estimated ? .72 : .9, smoothFactor: 0,
			dashArray: estimated ? '8 5' : undefined, className: 'road-traffic-line',
		}).bindTooltip('', { sticky: true }).addTo(layer);
		return { profile, line };
	});
	return {
		update(clock) {
			for (const { profile, line } of lines) {
				const { factor, load } = trafficLevel(profile, clock, data.influence);
				line.setStyle({ color: trafficColor(factor) });
				const label = document.createElement('span');
				label.textContent = (profile.label || profile.profile_id) +
					' · скорость ×' + factor.toFixed(2) + ' · расчётная загрузка ' + Math.round(load * 100) + '%';
				line.setTooltipContent(label);
			}
		},
		remove() { layer.remove(); },
	};
}
