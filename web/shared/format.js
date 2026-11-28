const timeZone = 'Asia/Yekaterinburg';
const time = new Intl.DateTimeFormat('ru-RU', {
	timeZone, hour: '2-digit', minute: '2-digit', second: '2-digit',
});
export const localDay = new Intl.DateTimeFormat('ru-RU', { timeZone, day: '2-digit', month: '2-digit', year: 'numeric', weekday: 'short' });
export const localDateTime = new Intl.DateTimeFormat('ru-RU', { timeZone, dateStyle: 'short', timeStyle: 'medium' });
export const clock = (at) => at ? time.format(new Date(at)) : '—';
export const wholeMeters = new Intl.NumberFormat('ru-RU', { maximumFractionDigits: 0 });
export const kilometers = new Intl.NumberFormat('ru-RU', { minimumFractionDigits: 1, maximumFractionDigits: 1 });
export const seconds = new Intl.NumberFormat('ru-RU', { maximumFractionDigits: 2 });
export const stopStatuses = { on_time: 'Вовремя', late: 'Опоздание', early: 'Опережение', missed: 'Пропуск', pending: 'Ожидается' };
export const problemLabels = {
	gps_loss: 'пропажа GPS', gps_noise: 'GPS-шум', road_detour: 'объезд по дорогам', gps_spike: 'выброс GPS',
};
const secondsInMinute = 60;
export function durationText(totalSeconds) {
	const rounded = Math.round(totalSeconds);
	const minutes = Math.floor(rounded / secondsInMinute);
	const rest = rounded % secondsInMinute;
	return minutes ? minutes + ' мин ' + rest + ' с' : rest + ' с';
}

