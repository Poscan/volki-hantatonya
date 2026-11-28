import { createApp } from 'vue';
import { createRouter, createWebHistory } from 'vue-router';
import { ElAlert, ElButton, ElInput, ElTag } from 'element-plus';
import 'element-plus/es/components/alert/style/css';
import 'element-plus/es/components/button/style/css';
import 'element-plus/es/components/input/style/css';
import 'element-plus/es/components/tag/style/css';
import 'element-plus/theme-chalk/dark/css-vars.css';
import 'leaflet/dist/leaflet.css';
import App from './App.vue';
import './style.css';

if ('serviceWorker' in navigator) {
	// Normal browser caching remains available before the worker controls the page.
	void navigator.serviceWorker.register(import.meta.env.BASE_URL + 'osm-tile-cache.js').catch(() => undefined);
}

const fleetPage = () => import('./pages/Fleet.vue');
const router = createRouter({
	history: createWebHistory(import.meta.env.BASE_URL),
	routes: [
		{ path: '/', redirect: { name: 'map' } },
		{ path: '/map', name: 'map', component: () => import('./pages/LiveMap.vue'), meta: { title: 'Карта', fullMap: true } },
		{ path: '/simulations', name: 'simulations', component: () => import('./pages/Simulations.vue'), meta: { title: 'Симуляции', fullMap: true } },
		{ path: '/runs', name: 'fleet', component: fleetPage, meta: { title: 'Массовый прогон', fullMap: true } },
		{ path: '/trip', name: 'trip', component: () => import('./pages/SingleTrip.vue'), meta: { title: 'Один рейс', fullMap: true } },
		{ path: '/analytics', name: 'analytics', component: () => import('./pages/Analytics.vue'), meta: { title: 'Аналитика' } },
		{ path: '/history', name: 'history', component: () => import('./pages/History.vue'), meta: { title: 'История' } },
		{ path: '/history/:runId', name: 'archive', component: fleetPage, props: true,
			meta: { title: 'Сохранённый прогон', section: 'history', fullMap: true } },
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

app.component('ElAlert', ElAlert);
app.component('ElButton', ElButton);
app.component('ElInput', ElInput);
app.component('ElTag', ElTag);
app.use(router);
router.isReady().then(() => app.mount('#app'));
