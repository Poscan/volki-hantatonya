import { onBeforeUnmount, ref } from 'vue';

export const mobileQuery = '(max-width: 740px)';

export function useMobile() {
	const media = window.matchMedia(mobileQuery);
	const isMobile = ref(media.matches);
	const sync = () => { isMobile.value = media.matches; };
	media.addEventListener('change', sync);
	onBeforeUnmount(() => media.removeEventListener('change', sync));
	return isMobile;
}
