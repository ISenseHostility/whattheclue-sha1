import { expect, test } from '@playwright/test';
import { GamePage, WRONG_GUESS } from './helpers';

test.describe('how to play', () => {
	test('explains the rules and offers a practice case', async ({ page }) => {
		await page.goto('/how-to-play');
		await expect(page.getByRole('heading', { level: 1, name: 'How to play' })).toBeVisible();
		for (const step of ['Read the case', 'Say what you think happened', 'Uncover the story', 'Every guess counts']) {
			await expect(page.getByRole('heading', { name: step })).toBeVisible();
		}
		await expect(page.getByTestId('game')).toHaveAttribute('data-kind', 'tutorial');
		await expect(page.getByTestId('game')).toContainText('Practice case');
	});

	test('a guess on the right track is marked warm', async ({ page }) => {
		await page.goto('/how-to-play');
		const game = new GamePage(page);
		await expect(game.game).toBeVisible();
		await game.guess('someone was hiding in his room');
		await expect(game.feedback).toContainText("Warm — you're onto something. Be more specific.");
		await expect(game.feedback.locator('[data-tone]')).toHaveAttribute('data-tone', 'warm');
		await expect(game.discovered()).toHaveCount(0);
		const row = page.getByTestId('guess').first();
		await expect(row).toHaveAttribute('data-outcome', 'warm');
		await expect(row).toContainText('Warm');
		// A statement on the right track is also answered: someone was hiding.
		await expect(row.locator('.sr-only')).toHaveText("Yes. Warm — you're onto something. Be more specific.");
	});

	test('questions and statements get a yes/no answer and cost a point', async ({ page }) => {
		await page.goto('/how-to-play');
		const game = new GamePage(page);
		await expect(game.game).toBeVisible();
		await expect(game.input).toHaveAttribute('placeholder', /Was anyone else there\?/);

		await game.guess('Is his wife hiding in the room?');
		await expect(game.feedback).toContainText('No.');
		await game.guess('Is it raining outside?');
		await expect(game.feedback).toContainText("That doesn't matter to the story. No new discoveries.");
		await game.guess('Why did he leave?');
		await expect(game.feedback).toContainText('No new discoveries.');
		await expect(game.feedback).not.toContainText('Yes.');
		// A statement is answered too.
		await game.guess('He saw something odd in the photo');
		await expect(game.feedback).toContainText('No. No new discoveries.');
		await expect(game.count).toHaveText('4');

		const rows = page.getByTestId('guess');
		await expect(rows.nth(3).getByTestId('answer')).toHaveText('No');
		await expect(rows.nth(2).getByTestId('answer')).toHaveText("Doesn't matter");
		await expect(rows.nth(1).getByTestId('answer')).toHaveCount(0);
		await expect(rows.nth(0).getByTestId('answer')).toHaveText('No');

		// A question that describes a hidden part answers yes and uncovers it.
		await game.guess('Was someone hiding under his bed?');
		await expect(game.feedback).toContainText('Yes. You uncovered part of the story.');
		await expect(game.discovered()).toHaveCount(1);
		const row = rows.first();
		await expect(row).toHaveAttribute('data-outcome', 'discovered');
		await expect(row.getByTestId('answer')).toHaveText('Yes');
		await expect(row.locator('.sr-only')).toHaveText('Yes. You uncovered part of the story.');

		// Answers are still there after a reload.
		await page.reload();
		await expect(page.getByTestId('guess').first().getByTestId('answer')).toHaveText('Yes');
	});

	test('the practice case can be solved with the suggested guesses and replayed', async ({ page }) => {
		await page.goto('/how-to-play');
		const game = new GamePage(page);
		await expect(game.game).toBeVisible();
		await game.guess(WRONG_GUESS);
		await expect(game.feedback).toContainText('No new discoveries.');

		const suggestions = page.getByRole('button', { name: /^“/ });
		const total = await suggestions.count();
		expect(total).toBe(4);
		const texts = await suggestions.allInnerTexts();
		for (const label of texts) {
			if (!(await game.open_())) break;
			const before = await game.guessCount();
			await page.getByRole('button', { name: label }).click();
			await expect(game.input).not.toHaveValue('');
			await game.input.press('Enter');
			await expect.poll(async () => ((await game.game.getAttribute('data-status')) === 'solved' ? before + 1 : game.guessCount())).toBe(before + 1);
		}
		await expect(game.game).toHaveAttribute('data-status', 'solved');
		await expect(page.getByTestId('result-note')).toContainText('never counts towards your statistics');
		await expect(page.getByTestId('share-text')).toHaveCount(0);

		await page.getByRole('button', { name: 'Practise again' }).click();
		await expect(game.game).toHaveAttribute('data-status', 'not_started');
		await expect(game.count).toHaveText('0');
		await expect(game.discovered()).toHaveCount(0);
	});

	test('practice never touches statistics, streaks or the leaderboard', async ({ page }) => {
		await page.goto('/how-to-play');
		const game = new GamePage(page);
		await expect(game.game).toBeVisible();
		await game.solve();

		await page.goto('/stats');
		await expect(page.getByTestId('stat-solved')).toHaveText('0');
		await expect(page.getByTestId('stat-streak')).toHaveText('0');
		await expect(page.getByText("You haven't played a mystery yet.")).toBeVisible();

		await page.goto('/archive?status=solved');
		await expect(page.getByRole('heading', { name: 'No mysteries match those filters' })).toBeVisible();
	});

	test('about, privacy and terms pages are available', async ({ page }) => {
		for (const [path, heading] of [
			['/about', /about/i],
			['/privacy', /privacy/i],
			['/terms', /terms/i]
		] as const) {
			await page.goto(path);
			await expect(page.getByRole('heading', { level: 1, name: heading })).toBeVisible();
		}
		// The legal texts are drafts and say so.
		await page.goto('/privacy');
		await expect(page.getByRole('main')).toContainText(/draft|review/i);
	});
});
