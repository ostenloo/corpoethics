import { defineConfig } from '@playwright/test';

export default defineConfig({
	testDir: './tests',
	timeout: 30_000,
	retries: 0,
	use: {
		baseURL: 'http://127.0.0.1:4173',
		channel: process.env.PW_CHANNEL || undefined,
		trace: 'on-first-retry'
	},
	webServer: [
		{
			command: 'node tests/mock-api.mjs',
			port: 4188,
			reuseExistingServer: false
		},
		{
			command: 'API_ORIGIN=http://127.0.0.1:4188 ADMIN_TOKEN=e2e-secret ORIGIN=http://127.0.0.1:4173 PORT=4173 HOST=127.0.0.1 node build',
			port: 4173,
			reuseExistingServer: false
		}
	]
});
