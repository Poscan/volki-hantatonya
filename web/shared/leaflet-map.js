import L from 'leaflet';

const cityCenter = [61.254, 73.396];
const cityBounds = [[61.17, 73.14], [61.37, 73.66]];
const minZoom = 12;
const maxZoom = 17;

export function createCityMap(canvas) {
	const map = L.map(canvas, {
		zoomControl: false,
		zoomAnimation: false,
		minZoom,
		maxZoom,
		maxBounds: cityBounds,
		maxBoundsViscosity: 1,
	}).setView(cityCenter, 13);
	L.control.zoom({ position: 'topright' }).addTo(map);
	// Тайлы отдаёт бэкенд из своего кэша на диске (сам ходит в OpenStreetMap
	// за недостающими). Границы и масштабы выше совпадают с tiles в configs/*.yml —
	// это проверяет internal/app/config_test.go.
	L.tileLayer('/tiles/{z}/{x}/{y}.png', {
		minZoom,
		maxZoom,
		noWrap: true,
		bounds: cityBounds,
		updateWhenIdle: true,
		updateWhenZooming: false,
		keepBuffer: 2,
		attribution: '&copy; участники <a href="https://www.openstreetmap.org/copyright">OpenStreetMap</a>',
	}).addTo(map);
	return map;
}

export function observeMapSize(map) {
	const observer = new ResizeObserver(() => map.invalidateSize({ pan: false }));
	observer.observe(map.getContainer());
	return () => observer.disconnect();
}
