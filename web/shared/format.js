const timeZone = 'Asia/Yekaterinburg';
const time = new Intl.DateTimeFormat('ru-RU', {
	timeZone, hour: '2-digit', minute: '2-digit', second: '2-digit',
});
export const localDateTime = new Intl.DateTimeFormat('ru-RU', { timeZone, dateStyle: 'short', timeStyle: 'medium' });
export const clock = (at) => at ? time.format(new Date(at)) : '—';
export const wholeMeters = new Intl.NumberFormat('ru-RU', { maximumFractionDigits: 0 });
export const seconds = new Intl.NumberFormat('ru-RU', { maximumFractionDigits: 2 });
export const stopStatuses = { on_time: 'Вовремя', late: 'Опоздание', early: 'Опережение', missed: 'Пропуск', pending: 'Ожидается' };
export const tripStatuses = { waiting: 'Ожидание GPS', running: 'В пути', completed: 'Завершён' };
export const eventNames = {
	late_start: 'Поздний выезд', delay: 'Задержка', early: 'Разгон', traffic: 'Пробка', deviation: 'Сход с маршрута',
	return: 'Возврат на маршрут', early_arrival: 'Раннее прибытие', late_arrival: 'Опоздание', missed_stop: 'Пропуск остановки',
	gps_noise: 'Шум GPS', gps_spike: 'Выброс GPS', gps_gap: 'Пропадание GPS',
};
