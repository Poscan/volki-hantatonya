<script setup>
import { useRoute } from 'vue-router';

const route = useRoute();
const navigation = [
	{ name: 'map', label: 'Карта' },
	{ name: 'simulations', label: 'Симуляции' },
	{ name: 'analytics', label: 'Аналитика' },
];
</script>

<template>
	<a class="skip-nav" href="#page-content">К содержанию</a>
	<header class="app-header">
		<div class="app-header__inner">
			<RouterLink class="app-brand" :to="{ name: 'map' }">Автобусы Сургута</RouterLink>
			<a v-if="route.meta.fullMap" class="app-map-credit" href="https://www.openstreetmap.org/copyright">
				© OpenStreetMap
			</a>
			<nav class="app-nav" aria-label="Разделы приложения">
				<RouterLink v-for="item in navigation" :key="item.name" :to="{ name: item.name }"
					:class="{ 'is-active': route.name === item.name }"
					:aria-current="route.name === item.name ? 'page' : undefined">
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
