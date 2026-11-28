import L from 'leaflet';

const compactZoomBelow = 14;
const phaseNames = { red: 'Красный', yellow: 'Жёлтый', green: 'Зелёный' };
const lampColors = ['red', 'yellow', 'green'];

export const trafficSignalTooltipOptions = { direction: 'top', offset: [0, -12] };

export function trafficSignalIcon() {
	const lamps = lampColors.map((color) => `<span class="traffic-signal__lamp traffic-signal__lamp--${color}"></span>`).join('');
	return L.divIcon({
		className: 'traffic-signal-marker',
		html: `<span class="traffic-signal">${lamps}</span><span class="traffic-signal-timer"></span>`,
		iconSize: [10, 26],
		iconAnchor: [5, 13],
	});
}

export function phaseCycle(phases) {
	let total = 0;
	for (const phase of phases) total += phase.seconds;
	return total;
}

export function trafficSignalPhase(phases, cycle, second, offset) {
	if (!Number.isFinite(second) || !cycle) return null;
	let elapsed = ((second + offset) % cycle + cycle) % cycle;
	for (const phase of phases) {
		if (elapsed < phase.seconds) return { color: phase.color, remaining: phase.seconds - elapsed };
		elapsed -= phase.seconds;
	}
	return null;
}

export function showTrafficSignalPhase(marker, phase) {
	const element = marker.getElement();
	if (!element || !phase) return;
	element.dataset.phase = phase.color;
	element.querySelector('.traffic-signal-timer').textContent = phase.remaining + ' с';
}

export function trafficSignalTooltip(phase) {
	return phase ? 'Симуляция: ' + phaseNames[phase.color] + ' · до переключения ' + phase.remaining + ' с' : 'Симуляция фаз';
}

export function updateTrafficSignalSize(element, zoom) {
	element.classList.toggle('traffic-signals-compact', zoom < compactZoomBelow);
}
