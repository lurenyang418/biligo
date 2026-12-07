import { fileURLToPath } from 'node:url';
import tailwindcss from '@tailwindcss/vite';
import { svelte } from '@sveltejs/vite-plugin-svelte';
import { defineConfig } from 'vite';

export default defineConfig({
	publicDir: 'static',
	resolve: {
		alias: {
			$lib: fileURLToPath(new URL('./src/lib', import.meta.url))
		}
	},
	build: {
		outDir: 'dist',
		emptyOutDir: true
	},
	plugins: [tailwindcss(), svelte()],
	server: {
		proxy: {
			'/api/ws': { target: 'ws://localhost:2233', ws: true },
			'/api': 'http://localhost:2233'
		}
	}
});
