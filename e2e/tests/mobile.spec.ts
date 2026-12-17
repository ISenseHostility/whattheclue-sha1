import { expect, test } from '@playwright/test';
import { GamePage, WRONG_GUESS } from './helpers';

// Runs in the "mobile" project (a phone viewport with touch input).
test.describe('mobile play', () => {
	test('the daily mystery fits a phone screen without sideways scrolling', async ({ page }) => {
		await new GamePage(page).open();
		const overflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
		expect(overflow).toBeLessThanOrEqual(0);

		// Touch targets are comfortably large.
		for (const id of ['guess-submit', 'give-up', 'menu-button', 'theme-toggle']) {
			const box = await page.getByTestId(id).boundingBox();
			expect(box, id).not.toBeNull();
			expect(box!.height, id).toBeGreaterThanOrEqual(36);
			expect(box!.width, id).toBeGreaterThanOrEqual(36);
		}
		// The text field uses at least 16px text, so iOS does not zoom the page.
		const fontSize = await page.getByTestId('guess-input').evaluate((el) => parseFloat(getComputedStyle(el).fontSize));
		expect(fontSize).toBeGreaterThanOrEqual(16);
	});

	test('a whole mystery can be played with touch', async ({ page }) => {
		const game = await new GamePage(page).open();
		await game.input.tap();
		await game.input.fill(WRONG_GUESS);
		await page.getByTestId('guess-submit').tap();
		await expect(game.count).toHaveText('1');
		await game.solve();
		await expect(page.getByTestId('result-title')).toContainText('Solved in');
		await expect(page.getByTestId('share-copy')).toBeVisible();
		const overflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
		expect(overflow).toBeLessThanOrEqual(0);
	});

	test('the menu reaches every page', async ({ page }) => {
		await new GamePage(page).open();
		const menu = page.getByRole('dialog', { name: 'Menu' });
		for (const [label, heading] of [
			['Archive', 'The archive'],
			['Leaderboard', 'Leaderboard'],
			['Statistics', 'Statistics'],
			['How to play', 'How to play']
		]) {
			await page.getByTestId('menu-button').tap();
			await expect(menu).toBeVisible();
			await menu.getByRole('link', { name: label, exact: true }).tap();
			await expect(page.getByRole('heading', { level: 1, name: heading })).toBeVisible();
			await expect(menu).toBeHidden();
			const overflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
			expect(overflow, `${label} overflows`).toBeLessThanOrEqual(0);
		}
		await page.getByTestId('menu-button').tap();
		await expect(menu.getByRole('link', { name: 'Sign in' })).toBeVisible();
		await menu.getByRole('button', { name: 'Close menu' }).tap();
		await expect(menu).toBeHidden();
	});
});
