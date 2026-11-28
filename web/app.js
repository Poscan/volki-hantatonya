const { createApp } = Vue;
const { createRouter, createWebHistory, useRoute } = VueRouter;

const navigation = [
	{ name: 'map', label: 'Карта' },
	{ name: 'fleet', label: 'Массовый прогон' },
	{ name: 'trip', label: 'Один рейс' },
	{ name: 'history', label: 'История' },
];
const fleetPage = () => import('./pages/Fleet.js');
const router = createRouter({
	history: createWebHistory('/app/'),
	routes: [
		{ path: '/', redirect: { name: 'map' } },
		{ path: '/map', name: 'map', component: () => import('./pages/LiveMap.js'), meta: { title: 'Карта' } },
		{ path: '/runs', name: 'fleet', component: fleetPage, meta: { title: 'Массовый прогон' } },
		{ path: '/trip', name: 'trip', component: () => import('./pages/SingleTrip.js'), meta: { title: 'Один рейс' } },
		{ path: '/history', name: 'history', component: () => import('./pages/History.js'), meta: { title: 'История' } },
		{ path: '/history/:runId', name: 'archive', component: fleetPage, props: true,
			meta: { title: 'Сохранённый прогон', section: 'history' } },
		{ path: '/:pathMatch(.*)*', name: 'not-found', meta: { title: 'Страница не найдена' }, component: {
			template: '<section class="card"><h1>Страница не найдена</h1><RouterLink :to="{ name: \'map\' }">Открыть карту</RouterLink></section>',
		} },
	],
	scrollBehavior(_to, _from, saved) {
		return saved ?? { top: 0 };
	},
});

router.afterEach((route) => {
	document.title = route.meta.title + ' · Автобусы Сургута';
});

const app = createApp({
	setup() {
		return { navigation, route: useRoute() };
	},
	template: `
		<a class="skip-nav" href="#page-content">К содержанию</a>
		<header class="app-header">
			<div class="app-header__inner">
				<RouterLink class="app-brand" :to="{ name: 'map' }">Автобусы Сургута</RouterLink>
				<nav class="app-nav" aria-label="Разделы приложения">
					<RouterLink v-for="item in navigation" :key="item.name" :to="{ name: item.name }"
						:class="{ 'is-active': (route.meta.section ?? route.name) === item.name }"
						:aria-current="(route.meta.section ?? route.name) === item.name ? 'page' : undefined">
						{{ item.label }}
					</RouterLink>
				</nav>
			</div>
		</header>
		<main id="page-content" class="app-content" tabindex="-1">
			<RouterView v-slot="{ Component, route }"><component :is="Component" :key="route.path" /></RouterView>
		</main>
	`,
});

app.use(router);
router.isReady().then(() => app.mount('#app'));
