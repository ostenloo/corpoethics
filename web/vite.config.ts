import { sveltekit } from '@sveltejs/kit/vite';
import { defineConfig } from 'vite';

const apiOrigin = process.env.API_ORIGIN || 'http://127.0.0.1:8088';

export default defineConfig({
	plugins: [sveltekit()],
	server: {
		proxy: {
			'/v1': {
				target: apiOrigin,
				changeOrigin: true
			}
		}
	}
});
