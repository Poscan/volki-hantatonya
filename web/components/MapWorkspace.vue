<script setup>
import { computed, onBeforeUnmount, onMounted, ref, useId } from 'vue';
import { useMobile } from '../shared/mobile.js';
import './map-workspace.css';

defineProps({ title: { type: String, required: true }, wide: Boolean });

const root = ref(null);
const panel = ref(null);
const rightPanel = ref(null);
const bottomPanel = ref(null);
const sheetHeading = ref(null);
const open = ref(true);
const titleId = useId();
const controlsId = useId();
const isMobile = useMobile();

const sheetStates = ['peek', 'half', 'full'];
const halfSheetPart = 0.45;
const sheetTopGap = 12;
const dragThreshold = 6;
const sheetState = ref('half');
const stageHeight = ref(0);
const peekHeight = ref(64);
const dragHeight = ref(null);
let drag = null;
let resizeObserver = null;

function heightFor(state) {
	if (state === 'peek') return peekHeight.value;
	if (state === 'half') return Math.max(peekHeight.value, Math.round(stageHeight.value * halfSheetPart));
	return Math.max(peekHeight.value, stageHeight.value - sheetTopGap);
}

const sheetHeight = computed(() => dragHeight.value ?? heightFor(sheetState.value));
const sheetBodyShown = computed(() => sheetHeight.value > peekHeight.value);

function nearestSheetState(height) {
	let nearest = sheetStates[0];
	for (const state of sheetStates) {
		if (Math.abs(heightFor(state) - height) < Math.abs(heightFor(nearest) - height)) nearest = state;
	}
	return nearest;
}

function nextSheetState() {
	if (sheetState.value === 'peek') return 'half';
	if (sheetState.value === 'half') return 'full';
	return 'half';
}

function toggleSheet() {
	sheetState.value = sheetState.value === 'peek' ? 'half' : 'peek';
}

function startDrag(event) {
	if (event.button > 0 || event.target.closest('button')) return;
	drag = { y: event.clientY, height: sheetHeight.value, moved: false };
	event.currentTarget.setPointerCapture(event.pointerId);
}

function moveDrag(event) {
	if (!drag) return;
	const shift = drag.y - event.clientY;
	if (Math.abs(shift) > dragThreshold) drag.moved = true;
	if (!drag.moved) return;
	dragHeight.value = Math.min(heightFor('full'), Math.max(heightFor('peek'), drag.height + shift));
}

function endDrag() {
	if (!drag) return;
	sheetState.value = drag.moved ? nearestSheetState(dragHeight.value) : nextSheetState();
	drag = null;
	dragHeight.value = null;
}

function measureSizes() {
	stageHeight.value = root.value?.clientHeight ?? 0;
	if (sheetHeading.value) peekHeight.value = sheetHeading.value.offsetHeight;
}

function showMapPart() {
	if (sheetState.value === 'full') sheetState.value = 'half';
}

function mobileFitOptions(height) {
	showMapPart();
	const margin = 20;
	const covered = Math.min(heightFor(sheetState.value), height * halfSheetPart);
	return { paddingTopLeft: [margin, margin], paddingBottomRight: [margin + 40, margin + covered] };
}

function fitOptions({ x: width, y: height }) {
	if (isMobile.value) return mobileFitOptions(height);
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

onMounted(() => {
	resizeObserver = new ResizeObserver(measureSizes);
	resizeObserver.observe(root.value);
	measureSizes();
});

onBeforeUnmount(() => resizeObserver?.disconnect());

defineExpose({ fitOptions });
</script>

<template>
	<section ref="root" class="map-workspace" :class="{ 'map-workspace--wide': wide }" :aria-labelledby="titleId">
		<div class="map-workspace__stage">
			<slot name="map" :fit-options="fitOptions" />
		</div>
		<aside v-if="isMobile" class="map-workspace__sheet" :class="{ 'is-dragging': dragHeight !== null }"
			:style="{ height: sheetHeight + 'px' }" :aria-labelledby="titleId">
			<header ref="sheetHeading" class="map-workspace__sheet-heading"
				@pointerdown="startDrag" @pointermove="moveDrag" @pointerup="endDrag" @pointercancel="endDrag">
				<span class="map-workspace__grip" aria-hidden="true"></span>
				<div class="map-workspace__heading">
					<h1 :id="titleId">{{ title }}</h1>
					<ElButton native-type="button" :aria-expanded="sheetBodyShown" :aria-controls="controlsId" @click="toggleSheet">
						{{ sheetState === 'peek' ? 'Развернуть' : 'Свернуть' }}
					</ElButton>
				</div>
			</header>
			<div v-show="sheetBodyShown" :id="controlsId" class="map-workspace__controls">
				<div v-if="$slots.bottom" class="map-workspace__sheet-part">
					<slot name="bottom" />
				</div>
				<slot />
				<div v-if="$slots.right" class="map-workspace__sheet-part">
					<slot name="right" />
				</div>
			</div>
		</aside>
		<template v-else>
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
		</template>
	</section>
</template>
