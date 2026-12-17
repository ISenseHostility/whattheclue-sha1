import adapter from '@sveltejs/adapter-static';
import { sveltekit } from '@sveltejs/kit/vite';
import tailwindcss from '@tailwindcss/vite';
import { defineConfig } from 'vite';

// The app is built as a static single-page application and embedded into the
// Go binary (internal/webui/dist). The Go server serves index.html for every
// application route, so no server-side rendering is involved.
const api = process.env.WTC_API_ORIGIN ?? 'http://localhost:8080';

export default defineConfig({
	plugins: [
		tailwindcss(),
		sveltekit({
			compilerOptions: {
				runes: ({ filename }) =>
					filename.split(/[/\\]/).includes('node_modules') ? undefined : true
			},
			adapter: adapter({
				pages: '../internal/webui/dist',
				assets: '../internal/webui/dist',
				fallback: 'index.html',
				strict: false
			})
		})
	],
	build: {
		// Source maps are not published. The client never contains hidden
		// solution text either way; this just keeps the bundle lean.
		sourcemap: false
	},
	server: {
		proxy: {
			'/api': api,
			'/healthz': api,
			'/readyz': api,
			'/version': api
		}
	}
});
