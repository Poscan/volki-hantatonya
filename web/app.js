import { createApp } from 'vue';
import { createRouter, createWebHistory } from 'vue-router';
import { ElButton, ElInput, ElTag } from 'element-plus';
import 'element-plus/es/components/button/style/css';
import 'element-plus/es/components/input/style/css';
import 'element-plus/es/components/tag/style/css';
import 'element-plus/theme-chalk/dark/css-vars.css';
import 'leaflet/dist/leaflet.css';
import App from './App.vue';
import './style.css';

if ('serviceWorker' in navigator) {
	// Тайлы теперь кэширует бэкенд: снимаем прежний service worker,
	// который кэшировал тайлы OSM в браузере.
	void navigator.serviceWorker.getRegistrations()
		.then((regs) => Promise.all(regs
			.filter((r) => (r.active || r.waiting || r.installing)?.scriptURL.endsWith('/osm-tile-cache.js'))
			.map((r) => r.unregister())))
		.then(() => caches.delete('surgut-visible-osm-v1'))
		.catch(() => undefined);
}

const router = createRouter({
	history: createWebHistory(import.meta.env.BASE_URL),
	routes: [
		{ path: '/', redirect: { name: 'map' } },
		{ path: '/map', name: 'map', component: () => import('./pages/LiveMap.vue'), meta: { title: 'Карта', fullMap: true } },
		{ path: '/simulations', name: 'simulations', component: () => import('./pages/Simulations.vue'), meta: { title: 'Симуляции', fullMap: true } },
		{ path: '/analytics', name: 'analytics', component: () => import('./pages/Analytics.vue'), meta: { title: 'Аналитика' } },
		{ path: '/:pathMatch(.*)*', name: 'not-found', component: () => import('./pages/NotFound.vue'),
			meta: { title: 'Страница не найдена' } },
	],
	scrollBehavior(_to, _from, saved) {
		return saved ?? { top: 0 };
	},
});

router.afterEach((route) => {
	document.title = route.meta.title + ' · Автобусы Сургута';
});

const app = createApp(App);
const colorScheme = window.matchMedia('(prefers-color-scheme: dark)');
function syncColorScheme() {
	document.documentElement.classList.toggle('dark', colorScheme.matches);
}
syncColorScheme();
colorScheme.addEventListener('change', syncColorScheme);

app.component('ElButton', ElButton);
app.component('ElInput', ElInput);
app.component('ElTag', ElTag);
app.use(router);
router.isReady().then(() => app.mount('#app'));
