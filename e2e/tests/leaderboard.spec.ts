import { expect, test } from '@playwright/test';
import { GamePage, WRONG_GUESS, register, uniqueName } from './helpers';

test.describe('leaderboard and statistics', () => {
	test('a registered player appears on today\'s board after solving', async ({ page }) => {
		const { username } = await register(page);
		const game = await new GamePage(page).open();
		await game.guess(WRONG_GUESS);
		await game.solve();
		await expect(page.getByTestId('rank')).toContainText('#');

		await page.getByTestId('rank').click();
		await expect(page).toHaveURL(/\/leaderboard/);
		const mine = page.locator('[data-testid="board-row"][data-me="true"]');
		await expect(mine).toContainText(username);
		await expect(mine).toContainText('5');
		await expect(page.getByText(`listed as ${username}`)).toBeVisible();

		// Ranks never decrease down the table and equal scores share a rank.
		const rows = await page.getByTestId('board-row').evaluateAll((trs) =>
			trs.map((tr) => ({ rank: Number(tr.children[0].textContent), score: Number(tr.children[2].textContent) }))
		);
		for (let i = 1; i < rows.length; i++) {
			expect(rows[i].score).toBeGreaterThanOrEqual(rows[i - 1].score);
			if (rows[i].score === rows[i - 1].score) expect(rows[i].rank).toBe(rows[i - 1].rank);
			else expect(rows[i].rank).toBe(i + 1);
		}
	});

	test('guests join the board only when they choose a name', async ({ page }) => {
		const game = await new GamePage(page).open();
		await game.solve();
		await page.goto('/leaderboard');
		await expect(page.getByRole('heading', { name: 'Put your result on the board' })).toBeVisible();
		await expect(page.locator('[data-testid="board-row"][data-me="true"]')).toHaveCount(0);

		const alias = uniqueName('guest');
		await page.getByTestId('alias-input').fill(alias);
		await page.getByTestId('alias-save').click();
		const mine = page.locator('[data-testid="board-row"][data-me="true"]');
		await expect(mine).toContainText(alias);
		await expect(mine).toContainText('Guest');

		// Clearing the name takes the guest off the board again.
		await page.getByLabel('Display name').fill('');
		await page.getByRole('button', { name: 'Update' }).click();
		await expect(page.locator('[data-testid="board-row"][data-me="true"]')).toHaveCount(0);
	});

	test('giving up keeps a player off the board', async ({ page }) => {
		await register(page);
		const game = await new GamePage(page).open();
		await page.getByTestId('give-up').click();
		await page.getByTestId('give-up-confirm').click();
		await expect(game.game).toHaveAttribute('data-status', 'gave_up');
		await page.goto('/leaderboard');
		await expect(page.getByRole('heading', { level: 1, name: 'Leaderboard' })).toBeVisible();
		await expect(page.locator('[data-testid="board-row"][data-me="true"]')).toHaveCount(0);
	});

	test('moving between days: past boards are final', async ({ page }) => {
		await page.goto('/leaderboard');
		await expect(page.getByTestId('board-date')).toBeVisible();
		const today = await page.getByTestId('board-date').innerText();
		await expect(page.getByText('Live — closes at midnight')).toBeVisible();
		await expect(page.getByRole('button', { name: 'Next day' })).toBeDisabled();

		await page.getByRole('button', { name: 'Previous day' }).click();
		await expect(page.getByTestId('board-date')).not.toHaveText(today);
		await expect(page.getByText('Final standings')).toBeVisible();
		await expect(page).toHaveURL(/date=\d{4}-\d{2}-\d{2}/);

		await page.getByRole('button', { name: 'Next day' }).click();
		await expect(page.getByTestId('board-date')).toHaveText(today);

		await page.goto('/leaderboard?date=2999-01-01');
		await expect(page.getByRole('alert')).toBeVisible();
	});

	test('statistics reflect what was played', async ({ page }) => {
		await page.goto('/stats');
		await expect(page.getByText("You haven't played a mystery yet.")).toBeVisible();
		await expect(page.getByTestId('stat-streak')).toHaveText('0');

		const game = await new GamePage(page).open();
		await game.guess(WRONG_GUESS);
		await game.solve();

		await page.goto('/stats');
		await expect(page.getByTestId('stat-streak')).toHaveText('1');
		await expect(page.getByTestId('stat-solved')).toHaveText('1');
		await expect(page.getByTestId('stats')).toContainText('1 on the day');
		await expect(page.getByTestId('stats')).toContainText('100%');
		await expect(page.getByTestId('stats')).toContainText('5.0');
		await expect(page.getByRole('heading', { name: 'Recent cases' })).toBeVisible();
		await expect(page.getByText('These statistics are stored for this browser only.')).toBeVisible();
	});
});
