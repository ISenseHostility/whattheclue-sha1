import { expect, test } from '@playwright/test';
import { GamePage, WRONG_GUESS, secrets } from './helpers';

test.describe('sharing', () => {
	test('the result is copied to the clipboard without spoilers', async ({ page, context }) => {
		await context.grantPermissions(['clipboard-read', 'clipboard-write']);
		const game = await new GamePage(page).open();
		const title = await game.title();
		await game.guess(WRONG_GUESS);
		await game.solve();

		await page.getByTestId('share-copy').click();
		await expect(page.getByTestId('share-copy')).toContainText('Copied');
		await expect(page.getByRole('status').filter({ hasText: 'Result copied' })).toBeVisible();

		const copied = await page.evaluate(() => navigator.clipboard.readText());
		expect(copied).toBe(await page.getByTestId('share-text').innerText());
		const lines = copied.split('\n');
		expect(lines[0]).toMatch(/^WhatTheClue #\d+ — solved in 5 guesses$/);
		// One square per guess: a miss, then four finds.
		expect(lines[1].split(" ")).toHaveLength(5);
		expect(lines[1]).toBe("⬛ 🟩 🟩 🟩 🟩");
		// The link is the configured public address, not something from the request.
		expect(lines[lines.length - 1]).toBe(new URL(page.url()).origin);
		expect(copied).not.toContain(title);
		for (const secret of secrets(title)) expect(copied).not.toContain(secret);
	});

	test('the system share sheet is offered where the browser has one', async ({ page }) => {
		await page.addInitScript(() => {
			(window as unknown as { shared: unknown[] }).shared = [];
			Object.defineProperty(navigator, 'share', {
				configurable: true,
				value: async (data: unknown) => {
					(window as unknown as { shared: unknown[] }).shared.push(data);
				}
			});
		});
		const game = await new GamePage(page).open();
		await game.solve();
		await page.getByTestId('share-native').click();
		const shared = await page.evaluate(() => (window as unknown as { shared: { text: string }[] }).shared);
		expect(shared).toHaveLength(1);
		expect(shared[0].text).toContain('WhatTheClue #');
	});

	test('pages carry social preview metadata without any solution text', async ({ page, request }) => {
		const html = await (await request.get('/')).text();
		expect(html).toMatch(/<meta property="og:title" content="[^"]*WhatTheClue/);
		expect(html).toMatch(/<meta property="og:image" content="http:\/\/127\.0\.0\.1:\d+\/og-image\.png"/);
		expect(html).toMatch(/<meta name="twitter:card" content="summary_large_image"/);
		expect(html).toMatch(/<meta name="description" content="[^"]+"/);
		const image = await request.get('/og-image.png');
		expect(image.status()).toBe(200);
		expect(image.headers()['content-type']).toBe('image/png');
		await page.goto('/');
		await expect(page).toHaveTitle(/WhatTheClue/);
	});
});
