function axisRange(panel) {
	let min = 0;
	let max = 0;
	for (const { points } of panel.series) {
		for (const { value } of points) {
			min = Math.min(min, value);
			max = Math.max(max, value);
		}
	}
	for (const { value } of panel.lines ?? []) {
		min = Math.min(min, value);
		max = Math.max(max, value);
	}
	const rawStep = (max - min || 1) / 4;
	const power = 10 ** Math.floor(Math.log10(rawStep));
	const step = Math.max(panel.wholeNumbers ? 1 : 0, ([1, 2, 2.5, 5, 10].find((n) => n * power >= rawStep)) * power);
	const lo = Math.floor(min / step) * step;
	const hi = Math.max(lo + step, Math.ceil(max / step) * step);
	return { lo, hi, step };
}

export const chartHeight = 180;
export const chartLeft = 41;
export const chartRight = 14;

const timeFormat = (options) => new Intl.DateTimeFormat('ru-RU', {
	timeZone: 'Asia/Yekaterinburg', hour: '2-digit', minute: '2-digit', ...options,
});
const preciseTime = timeFormat({ second: '2-digit' });
const shortTime = timeFormat({});
const dayTime = timeFormat({ month: 'numeric', day: 'numeric' });
const axisNumber = new Intl.NumberFormat('ru-RU', { maximumFractionDigits: 2 });

function stroke(ctx, x1, y1, x2, y2, color) {
	ctx.strokeStyle = color;
	ctx.beginPath();
	ctx.moveTo(x1, y1);
	ctx.lineTo(x2, y2);
	ctx.stroke();
}

function dot(ctx, x, y, color, radius) {
	ctx.fillStyle = color;
	ctx.beginPath();
	ctx.arc(x, y, radius, 0, Math.PI * 2);
	ctx.fill();
}

function drawSeries(ctx, series, x, y) {
	const { points, color, mode } = series;
	if (mode === 'points' || points.length === 1) {
		for (const point of points) dot(ctx, x(point.time), y(point.value), point.color ?? color, 3.1);
		return;
	}
	ctx.beginPath();
	ctx.strokeStyle = color;
	ctx.lineWidth = 1.7;
	for (const [i, point] of points.entries()) {
		const previous = points[i - 1];
		if (!previous || point.gapBefore) {
			ctx.moveTo(x(point.time), y(point.value));
		} else {
			if (mode === 'step') ctx.lineTo(x(point.time), y(previous.value));
			ctx.lineTo(x(point.time), y(point.value));
		}
	}
	ctx.stroke();
	ctx.lineWidth = 1;
	for (const [i, point] of points.entries()) {
		if ((!i || point.gapBefore) && (!points[i + 1] || points[i + 1].gapBefore)) {
			dot(ctx, x(point.time), y(point.value), color, 2.6);
		}
	}
}

export function drawTimeChart(canvas, width, panel, start, end, active) {
	const ratio = window.devicePixelRatio || 1;
	const pixelWidth = Math.round(width * ratio);
	const pixelHeight = Math.round(chartHeight * ratio);
	if (canvas.width !== pixelWidth || canvas.height !== pixelHeight) {
		canvas.width = pixelWidth;
		canvas.height = pixelHeight;
	}
	const ctx = canvas.getContext('2d');
	ctx.setTransform(ratio, 0, 0, ratio, 0, 0);
	ctx.clearRect(0, 0, width, chartHeight);
	ctx.font = '11px system-ui';

	const left = chartLeft;
	const right = width - chartRight;
	const top = 8;
	const bottom = chartHeight - 25;
	const span = end - start;
	const { lo, hi, step } = axisRange(panel);
	const x = (time) => left + (span ? (time - start) / span : 0.5) * (right - left);
	const y = (value) => bottom - (value - lo) / (hi - lo) * (bottom - top);

	ctx.textAlign = 'right';
	ctx.textBaseline = 'middle';
	for (let i = 0; i <= Math.round((hi - lo) / step); i++) {
		const value = lo + step * i;
		stroke(ctx, left, y(value), right, y(value), Math.abs(value) < step / 100 ? '#495565' : '#303844');
		ctx.fillStyle = '#a7b2c2';
		ctx.fillText(axisNumber.format(Math.abs(value) < step / 100 ? 0 : value), left - 6, y(value));
	}

	const intervals = span ? (width < 460 ? 2 : 4) : 0;
	const format = span < 600_000 ? preciseTime : span > 43_200_000 ? dayTime : shortTime;
	ctx.textBaseline = 'top';
	for (let i = 0; i <= intervals; i++) {
		const time = intervals ? start + span * i / intervals : start;
		const px = x(time);
		stroke(ctx, px, top, px, bottom, '#303844');
		ctx.fillStyle = '#a7b2c2';
		ctx.textAlign = !intervals ? 'center' : i === 0 ? 'left' : i === intervals ? 'right' : 'center';
		ctx.fillText(format.format(time), px, bottom + 6);
	}

	ctx.save();
	ctx.beginPath();
	ctx.rect(left - 2, top - 2, right - left + 4, bottom - top + 4);
	ctx.clip();
	for (const { color, intervals } of panel.bands ?? []) {
		ctx.fillStyle = color + '32';
		for (const band of intervals) {
			if (band.end < start || band.start > end) continue;
			const from = x(Math.max(start, band.start));
			const to = x(Math.min(end, band.end));
			ctx.fillRect(from, top, Math.max(2, to - from), bottom - top);
		}
	}
	ctx.setLineDash([5, 4]);
	for (const { color, value } of panel.lines ?? []) {
		stroke(ctx, left, y(value), right, y(value), color);
	}
	ctx.setLineDash([]);
	for (const series of panel.series) drawSeries(ctx, series, x, y);
	if (active != null) {
		const px = x(active);
		ctx.setLineDash([3, 3]);
		stroke(ctx, px, top, px, bottom, '#c6d2e3');
	}
	ctx.restore();
}
