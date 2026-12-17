import { defineConfig, devices } from '@playwright/test';

const port = Number(process.env.E2E_PORT ?? 18080);
const baseURL = `http://127.0.0.1:${port}`;

export default defineConfig({
	testDir: './tests',
	outputDir: './test-results',
	fullyParallel: true,
	forbidOnly: !!process.env.CI,
	retries: process.env.CI ? 1 : 0,
	workers: process.env.CI ? 2 : 4,
	timeout: 45_000,
	expect: { timeout: 8_000 },
	reporter: process.env.CI ? [['list'], ['html', { open: 'never' }]] : [['list']],
	use: {
		baseURL,
		locale: 'en-GB',
		timezoneId: 'Europe/Amsterdam',
		trace: 'off',
		screenshot: 'only-on-failure',
		video: 'off'
	},
	projects: [
		{
			name: 'desktop',
			use: { ...devices['Desktop Chrome'], viewport: { width: 1280, height: 860 } },
			testIgnore: /mobile\.spec\.ts/
		},
		{
			name: 'mobile',
			use: { ...devices['Pixel 7'] },
			testMatch: /(mobile|gameplay)\.spec\.ts/
		}
	],
	webServer: {
		command: 'bash scripts/serve.sh',
		url: `${baseURL}/readyz`,
		reuseExistingServer: false,
		timeout: 180_000,
		stdout: 'pipe',
		stderr: 'pipe'
	}
});
