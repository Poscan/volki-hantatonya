<script setup>
import { useRoute } from 'vue-router';

const route = useRoute();
const navigation = [
	{ name: 'map', label: 'Карта' },
	{ name: 'simulations', label: 'Симуляции' },
	{ name: 'fleet', label: 'Массовый прогон' },
	{ name: 'trip', label: 'Один рейс' },
	{ name: 'analytics', label: 'Аналитика' },
	{ name: 'history', label: 'История' },
];
</script>

<template>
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
	<main id="page-content" class="app-content" :class="{ 'app-content--map': route.meta.fullMap }" tabindex="-1">
		<RouterView v-slot="{ Component, route: current }">
			<component :is="Component" :key="current.path" />
		</RouterView>
	</main>
</template>
