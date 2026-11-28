import { CircleCheckFilled, CircleCloseFilled, Clock, MoreFilled, Timer, WarningFilled } from '@element-plus/icons-vue';
import { stopStatuses } from './format.js';

const stopLooks = {
	on_time: { type: 'success', icon: CircleCheckFilled },
	late: { type: 'warning', icon: Clock },
	early: { type: 'warning', icon: Timer },
	missed: { type: 'danger', icon: CircleCloseFilled },
	pending: { type: 'info', icon: MoreFilled },
};

export function stopBadge(status) {
	const look = stopLooks[status] ?? stopLooks.pending;
	return { ...look, label: stopStatuses[status] ?? status };
}

const foundBadge = { type: 'success', icon: CircleCheckFilled, label: 'OK' };
const missedBadge = { type: 'danger', icon: WarningFilled, label: 'Нет' };

export function checkBadge(ok) {
	return ok ? foundBadge : missedBadge;
}
