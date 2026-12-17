import { defineConfig } from '@playwright/test';
import base from './playwright.config';

// Captures the screenshots kept in docs/screenshots. Not part of the test run:
//   npm run screenshots
export default defineConfig({
	...base,
	testDir: './screens',
	fullyParallel: false,
	workers: 1,
	retries: 0,
	timeout: 180_000,
	projects: [{ name: 'screens' }]
});
