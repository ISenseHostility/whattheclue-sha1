import { expect, test } from '@playwright/test';
import { GamePage, WRONG_GUESS, secrets, seeds } from './helpers';

test.describe('archive', () => {
	test('lists past mysteries and never the future ones', async ({ page }) => {
		const request = page.request;
		await page.goto('/archive');
		await expect(page.getByRole('heading', { level: 1, name: 'The archive' })).toBeVisible();
		const items = page.getByTestId('archive-item');
		// Six back-filled days plus today.
		await expect(items).toHaveCount(7);
		await expect(page.getByTestId('archive-total')).toHaveText('7 mysteries');
		await expect(items.first()).toContainText('Today');

		// Mysteries scheduled for coming days are in the database, but no public
		// endpoint mentions them.
		const listed = await items.locator('.font-serif').allInnerTexts();
		const daily = seeds.filter((s) => s.kind !== 'tutorial').map((s) => s.title);
		const future = daily.filter((t) => !listed.includes(t));
		expect(future.length).toBeGreaterThan(0);
		const api = await (await request.get('/api/v1/archive?page_size=50')).text();
		for (const title of future) expect(api).not.toContain(title);

		const highest = Math.max(...(await items.locator('.num').allInnerTexts()).map((t) => Number(t.replace('#', ''))));
		const next = await request.get(`/api/v1/mysteries/${highest + 1}`);
		expect(next.status()).toBe(404);
		for (const title of future) for (const secret of secrets(title)) expect(await next.text()).not.toContain(secret);
	});

	test('an unreleased mystery shows a not-found state', async ({ page }) => {
		await page.goto('/archive/9999');
		await expect(page.getByRole('heading', { name: 'There is no mystery here' })).toBeVisible();
		await expect(page.getByRole('link', { name: 'Browse the archive' })).toBeVisible();
	});

	test('playing an old mystery is recorded but does not count for the day', async ({ page }) => {
		await page.goto('/archive');
		await page.getByTestId('archive-item').nth(2).click();
		const game = new GamePage(page);
		await expect(game.game).toHaveAttribute('data-kind', 'archive');
		await expect(game.game).toContainText('Archive play never affects your streak');

		await game.guess(WRONG_GUESS);
		await game.solve();
		await expect(page.getByTestId('result-note')).toContainText('Archive play');
		await expect(page.getByTestId('streak')).toHaveCount(0);
		await expect(page.getByTestId('rank')).toHaveCount(0);

		// It appears as solved in the archive, without the "official" mark…
		await page.goto('/archive?status=solved');
		const solved = page.getByTestId('archive-item');
		await expect(solved).toHaveCount(1);
		await expect(solved.first()).toHaveAttribute('data-status', 'solved');
		await expect(solved.first()).not.toContainText('Official');

		// …and the streak is untouched.
		await page.goto('/stats');
		await expect(page.getByTestId('stat-streak')).toHaveText('0');
		await expect(page.getByTestId('stat-solved')).toHaveText('1');
	});

	test('filters, search and ordering', async ({ page }) => {
		const game = await new GamePage(page).open('/archive/2');
		await game.guess(WRONG_GUESS);

		await page.goto('/archive');
		await page.getByLabel('Status').selectOption('in_progress');
		await expect(page).toHaveURL(/status=in_progress/);
		await expect(page.getByTestId('archive-item')).toHaveCount(1);
		await expect(page.getByTestId('archive-item').first()).toContainText('#2');

		await page.getByLabel('Status').selectOption('unplayed');
		await expect(page.getByTestId('archive-item')).toHaveCount(6);

		await page.getByLabel('Status').selectOption('');
		await page.getByLabel('Order').selectOption('oldest');
		await expect(page.getByTestId('archive-item').first()).toContainText('#1');

		const title = await page.getByTestId('archive-item').first().locator('.font-serif').innerText();
		await page.getByLabel('Search titles').fill(title.slice(0, 9));
		await page.getByLabel('Search titles').press('Enter');
		await expect(page.getByTestId('archive-item').first()).toContainText(title);

		await page.getByLabel('Search titles').fill('zzzz no such title');
		await page.getByLabel('Search titles').press('Enter');
		await expect(page.getByRole('heading', { name: 'No mysteries match those filters' })).toBeVisible();
		await page.getByRole('link', { name: 'Clear filters' }).click();
		await expect(page.getByTestId('archive-item')).toHaveCount(7);
	});

	test('moving between neighbouring mysteries', async ({ page }) => {
		await new GamePage(page).open('/archive/2');
		const nav = page.getByRole('navigation', { name: 'Neighbouring mysteries' });
		await nav.getByRole('link', { name: '#3' }).click();
		await expect(page.getByTestId('case-number')).toHaveText('Case #3');
		await nav.getByRole('link', { name: '#2' }).click();
		await expect(page.getByTestId('case-number')).toHaveText('Case #2');
	});
});
