const timeZone = 'Asia/Yekaterinburg';
const time = new Intl.DateTimeFormat('ru-RU', {
	timeZone, hour: '2-digit', minute: '2-digit', second: '2-digit',
});
export const localDateTime = new Intl.DateTimeFormat('ru-RU', { timeZone, dateStyle: 'short', timeStyle: 'medium' });
export const clock = (at) => at ? time.format(new Date(at)) : '—';
export const wholeMeters = new Intl.NumberFormat('ru-RU', { maximumFractionDigits: 0 });
export const seconds = new Intl.NumberFormat('ru-RU', { maximumFractionDigits: 2 });
export const stopStatuses = { on_time: 'Вовремя', late: 'Опоздание', early: 'Опережение', missed: 'Пропуск', pending: 'Ожидается' };
