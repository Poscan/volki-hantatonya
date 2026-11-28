import L from 'leaflet';

const local = new Intl.DateTimeFormat('en-GB', {
	timeZone: 'Asia/Yekaterinburg', weekday: 'short',
	hour: '2-digit', minute: '2-digit', second: '2-digit', hourCycle: 'h23',
});

export function trafficClock(epochSeconds, slotMinutes = 15) {
	const parts = Object.fromEntries(local.formatToParts(epochSeconds * 1000).map(({ type, value }) => [type, value]));
	const seconds = Number(parts.hour) * 3600 + Number(parts.minute) * 60 + Number(parts.second);
	const slotSeconds = slotMinutes * 60;
	return {
		label: parts.hour + ':' + parts.minute,
		slot: Math.floor(seconds / slotSeconds),
		mix: (seconds % slotSeconds) / slotSeconds,
		weekend: parts.weekday === 'Sat' || parts.weekday === 'Sun',
		nextWeekend: parts.weekday === 'Fri' || parts.weekday === 'Sat',
	};
}

export function trafficLevel(profile, clock, influence) {
	const day = (weekend) => weekend ? profile.weekend : profile.weekday;
	const currentDay = day(clock.weekend);
	const last = currentDay.length - 1;
	const followsHalfHour = profile.source_slot_minutes === 30 && last === 95 && clock.slot >= last - 1;
	const current = currentDay[followsHalfHour ? last - 1 : clock.slot];
	const next = followsHalfHour || clock.slot === last ? day(clock.nextWeekend)[0] : currentDay[clock.slot + 1];
	const fraction = followsHalfHour ? (clock.slot - (last - 1) + clock.mix) / 2 : clock.mix;
	const raw = current.speed_factor + (next.speed_factor - current.speed_factor) * fraction;
	return {
		factor: Math.max(.05, 1 - (1 - raw) * influence),
		load: current.load_ratio + (next.load_ratio - current.load_ratio) * fraction,
	};
}

export const trafficColors = ['#2db784', '#eea324', '#dc4e58'];
export function trafficColor(factor) {
	const colorRamp = [.98, .90, .72];
	if (factor >= colorRamp[0]) return trafficColors[0];
	if (factor <= colorRamp[2]) return trafficColors[2];
	const start = factor >= colorRamp[1] ? 0 : 1;
	const fraction = (colorRamp[start] - factor) / (colorRamp[start] - colorRamp[start + 1]);
	const components = [1, 3, 5].map((offset) => {
		const a = Number.parseInt(trafficColors[start].slice(offset, offset + 2), 16);
		const b = Number.parseInt(trafficColors[start + 1].slice(offset, offset + 2), 16);
		return Math.round(a + (b - a) * fraction).toString(16).padStart(2, '0');
	});
	return '#' + components.join('');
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
		const estimated = profile.estimated || profile.profile_id === 'synthetic_arterial';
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
