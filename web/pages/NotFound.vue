<script setup>
const mapPage = { name: 'map' };
</script>

<template>
	<section class="card">
		<h1>Страница не найдена</h1>
		<RouterLink :to="mapPage">Открыть карту</RouterLink>
	</section>
</template>
