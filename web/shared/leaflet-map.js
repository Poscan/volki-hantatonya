import L from 'leaflet';

export function createCityMap(canvas) {
	const map = L.map(canvas, { zoomControl: false, zoomAnimation: false }).setView([61.254, 73.396], 13);
	L.control.zoom({ position: 'topright' }).addTo(map);
	return map;
}

export function createBasemap() {
	return L.tileLayer('https://{s}.tile.openstreetmap.org/{z}/{x}/{y}.png', {
		maxZoom: 19,
		attribution: '&copy; участники <a href="https://www.openstreetmap.org/copyright">OpenStreetMap</a>',
	});
}

export function observeMapSize(map) {
	const observer = new ResizeObserver(() => map.invalidateSize({ pan: false }));
	observer.observe(map.getContainer());
	return () => observer.disconnect();
}
