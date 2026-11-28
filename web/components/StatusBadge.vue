<script setup>
import { ElIcon } from 'element-plus';
import 'element-plus/es/components/icon/style/css';

defineProps({ badge: { type: Object, required: true } });
</script>

<template>
	<ElTag :type="badge.type" size="small" disable-transitions class="status-badge">
		<ElIcon class="status-badge__icon"><component :is="badge.icon" /></ElIcon>
		{{ badge.label }}
	</ElTag>
</template>
