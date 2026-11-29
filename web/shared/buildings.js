// Здания для 3D-карты. Между открытиями вкладки хранятся в памяти, между
// перезагрузками — в HTTP-кэше браузера (Cache-Control и ETag сервера).
let cached;

const pause = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

// Мобильная сеть может оборвать ответ, поэтому несколько попыток.
async function request(attempts = 4) {
	for (let attempt = 1; ; attempt++) {
		try {
			const response = await fetch('/api/v1/buildings');
			if (!response.ok) throw new Error('HTTP ' + response.status);
			return await response.json();
		} catch (error) {
			if (attempt === attempts) throw error;
			await pause(attempt * 2000);
		}
	}
}

export function loadBuildings() {
	cached ??= request().catch((error) => {
		cached = undefined;
		throw error;
	});
	return cached;
}
