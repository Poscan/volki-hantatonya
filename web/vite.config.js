import vue from '@vitejs/plugin-vue';
import { defineConfig } from 'vite';

export default defineConfig({
	base: '/app/',
	plugins: [vue()],
	build: { license: true },
	// воркер MapLibre — ES-модуль
	worker: { format: 'es' },
	server: {
		proxy: { '/api': 'http://127.0.0.1:8080', '/tiles': 'http://127.0.0.1:8080' },
	},
});
