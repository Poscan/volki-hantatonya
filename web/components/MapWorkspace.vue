<script setup>
import { ref, useId } from 'vue';
import './map-workspace.css';

defineProps({ title: { type: String, required: true }, wide: Boolean });

const panel = ref(null);
const rightPanel = ref(null);
const bottomPanel = ref(null);
const open = ref(true);
const titleId = useId();
const controlsId = useId();

function fitOptions({ x: width, y: height }) {
	const margin = 28;
	const paddingTopLeft = [margin, margin];
	if (panel.value) {
		const bounds = panel.value.getBoundingClientRect();
		if (width <= 740 || !open.value) {
			paddingTopLeft[1] += Math.min(bounds.height, height / 2);
		} else {
			paddingTopLeft[0] += bounds.width;
		}
	}
	const paddingBottomRight = [margin, margin];
	const lowerOverlay = bottomPanel.value?.offsetHeight ?? 0;
	let reservedHeight = lowerOverlay;
	if (rightPanel.value) {
		if (width > 1000) {
			paddingBottomRight[0] += rightPanel.value.offsetWidth + 52;
		} else {
			reservedHeight = Math.min(height * .35, rightPanel.value.offsetHeight + (lowerOverlay ? 88 : 0));
		}
	}
	paddingBottomRight[1] += Math.max(lowerOverlay, reservedHeight);
	return { paddingTopLeft, paddingBottomRight };
}

defineExpose({ fitOptions });
</script>

<template>
	<section class="map-workspace" :class="{ 'map-workspace--wide': wide }" :aria-labelledby="titleId">
		<div class="map-workspace__stage">
			<slot name="map" :fit-options="fitOptions" />
		</div>
		<aside ref="panel" class="map-workspace__panel" :class="{ 'is-collapsed': !open }" :aria-labelledby="titleId">
			<header class="map-workspace__heading">
				<h1 :id="titleId">{{ title }}</h1>
				<ElButton size="small" native-type="button" :aria-expanded="open" :aria-controls="controlsId" @click="open = !open">
					{{ open ? 'Свернуть' : 'Развернуть' }}
				</ElButton>
			</header>
			<div v-show="open" :id="controlsId" class="map-workspace__controls">
				<slot />
			</div>
		</aside>
		<aside v-if="$slots.right" ref="rightPanel" class="map-workspace__right">
			<slot name="right" />
		</aside>
		<div v-if="$slots.bottom" ref="bottomPanel" class="map-workspace__bottom">
			<slot name="bottom" />
		</div>
	</section>
</template>
