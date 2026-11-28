import { ref, shallowRef } from 'vue';

// Preserve the selected trip when navigating away.
export const routes = shallowRef([]);
export const routeId = ref('');
export const scenario = ref('incidents');
export const threshold = ref(100);
export const trip = shallowRef(null);
