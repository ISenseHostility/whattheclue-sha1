import { expect, test } from '@playwright/test';
import { GamePage, WRONG_GUESS, answers, secrets, seed, watchConsole } from './helpers';

test.describe('daily mystery', () => {
	test('a first-time visitor sees the case with every part hidden', async ({ page }) => {
		const problems = watchConsole(page);
		const game = await new GamePage(page).open();

		await expect(page.getByTestId('case-number')).toHaveText(/Case #\d+/);
		await expect(page.getByTestId('story')).not.toBeEmpty();
		await expect(page.getByTestId('question')).not.toBeEmpty();
		await expect(game.count).toHaveText('0');
		await expect(game.fragments).toHaveCount(4);
		await expect(game.discovered()).toHaveCount(0);
		await expect(page.getByTestId('progress')).toHaveText(/0\s+of\s+4\s+parts uncovered/);
		await expect(game.input).toBeVisible();

		// Nothing about the hidden story reaches the browser: not in the DOM,
		// not in the accessibility tree and not in storage.
		const title = await game.title();
		const html = await page.content();
		const storage = await page.evaluate(() => JSON.stringify({ ...localStorage }) + JSON.stringify({ ...sessionStorage }));
		for (const secret of secrets(title)) {
			expect(html).not.toContain(secret);
			expect(storage).not.toContain(secret);
		}
		const hidden = page.getByRole('img', { name: /not uncovered yet/ });
		await expect(hidden).toHaveCount(4);

		expect(problems).toEqual([]);
	});

	test('every hidden part has the same placeholder size', async ({ page }) => {
		const game = await new GamePage(page).open();
		const sizes = await game.fragments.evaluateAll((els) =>
			els.map((el) => {
				const r = el.getBoundingClientRect();
				return `${Math.round(r.width)}x${Math.round(r.height)}`;
			})
		);
		expect(new Set(sizes).size).toBe(1);
	});

	test('a wrong guess costs a point and uncovers nothing', async ({ page }) => {
		const game = await new GamePage(page).open();
		await game.guess(WRONG_GUESS);
		await expect(game.feedback).toContainText('No new discoveries.');
		await expect(game.count).toHaveText('1');
		await expect(game.discovered()).toHaveCount(0);
		await expect(page.getByTestId('guess')).toHaveCount(1);
		await expect(page.getByTestId('guess').first()).toHaveAttribute('data-outcome', 'none');
	});

	test('a correct guess uncovers a part and a repeat is recognised', async ({ page }) => {
		const game = await new GamePage(page).open();
		const [first] = answers(await game.title());

		await game.guess(first);
		await expect(game.feedback).toContainText('You uncovered part of the story.');
		await expect(game.discovered()).toHaveCount(1);
		await expect(page.getByTestId('progress')).toHaveText(/1\s+of\s+4/);

		// The very same text again is refused without costing a point.
		await game.input.fill(first);
		await game.input.press('Enter');
		await expect(game.feedback).toContainText(/already/i);
		await expect(game.count).toHaveText('1');
	});

	test('the game survives a page refresh', async ({ page }) => {
		const game = await new GamePage(page).open();
		const list = answers(await game.title());
		await game.guess(WRONG_GUESS);
		await game.guess(list[1]);
		await game.input.fill('a half-typed theory');

		await page.reload();
		await expect(game.game).toBeVisible();
		await expect(game.count).toHaveText('2');
		await expect(game.discovered()).toHaveCount(1);
		await expect(page.getByTestId('guess')).toHaveCount(2);
		await expect(game.input).toHaveValue('a half-typed theory');
	});

	test('a complete mystery from the first guess to the result', async ({ page }) => {
		const problems = watchConsole(page);
		const game = await new GamePage(page).open();
		const title = await game.title();

		await game.guess(WRONG_GUESS);
		const parts = await game.solve();

		await expect(page.getByTestId('result-title')).toHaveText(`Solved in ${parts + 1} guesses`);
		await expect(page.getByTestId('result-note')).toContainText('Official result');
		await expect(game.discovered()).toHaveCount(4);
		await expect(game.input).toHaveCount(0);
		await expect(page.getByTestId('streak')).toHaveText('1');

		// The share text is spoiler-free.
		const share = await page.getByTestId('share-text').innerText();
		expect(share).toContain('WhatTheClue');
		expect(share).toContain(`${parts + 1}`);
		expect(share).not.toContain(title);
		for (const secret of secrets(title)) expect(share).not.toContain(secret);

		// The countdown to the next mystery is running.
		const result = page.getByTestId('result');
		await expect(result).toContainText(/Next mystery in\s+\d{1,2}:\d{2}:\d{2}/);
		const before = await result.innerText();
		await expect.poll(async () => result.innerText(), { timeout: 5000 }).not.toBe(before);

		// Still solved after a reload, and no further guesses are possible.
		await page.reload();
		await expect(game.game).toHaveAttribute('data-status', 'solved');
		await expect(game.input).toHaveCount(0);
		expect(problems).toEqual([]);
	});

	test('one guess can uncover several parts', async ({ page }) => {
		const game = await new GamePage(page).open();
		const list = answers(await game.title());
		await game.guess(`${list[0]}. ${list[1]}`);
		// Two parts named in one sentence. (The rule-based mock referee can find
		// a third in the combined wording; a single guess is charged either way.)
		await expect(game.feedback).toContainText(/You uncovered [23] parts of the story\./);
		expect(await game.discovered().count()).toBeGreaterThanOrEqual(2);
		await expect(game.count).toHaveText('1');
		await expect(page.getByTestId('guess').first()).toHaveAttribute('data-outcome', 'discovered');
	});

	test('giving up reveals the story and records no score', async ({ page }) => {
		const game = await new GamePage(page).open();
		await game.guess(WRONG_GUESS);

		await page.getByTestId('give-up').click();
		const dialog = page.getByRole('dialog', { name: 'Give up on this mystery?' });
		await expect(dialog).toBeVisible();
		await expect(dialog).toContainText('Your current streak will end.');
		await page.getByTestId('give-up-cancel').click();
		await expect(dialog).toBeHidden();
		await expect(game.game).toHaveAttribute('data-status', 'in_progress');

		await page.getByTestId('give-up').click();
		await page.getByTestId('give-up-confirm').click();
		await expect(game.game).toHaveAttribute('data-status', 'gave_up');
		await expect(page.getByTestId('result-title')).toHaveText('You gave up');
		// The whole story is readable, but none of it counts as uncovered.
		await expect(page.locator('[data-testid="fragment"][data-visible="true"]')).toHaveCount(4);
		await expect(game.discovered()).toHaveCount(0);
		for (const part of seed(await game.title()).fragments) await expect(game.game).toContainText(part.body);
		await expect(page.getByTestId('result-note')).toContainText('No score is recorded');
		await expect(page.getByTestId('share-text')).toContainText('gave up');
		await expect(page.getByTestId('rank')).toHaveCount(0);
	});

	test('guesses that are too short are stopped before they cost anything', async ({ page }) => {
		const game = await new GamePage(page).open();
		await game.input.fill('a');
		await page.getByTestId('guess-submit').click();
		await expect(game.feedback).toContainText('at least three characters');
		await expect(game.count).toHaveText('0');
	});

	test('Shift+Enter does not submit', async ({ page }) => {
		const game = await new GamePage(page).open();
		await game.input.fill('first line');
		await game.input.press('Shift+Enter');
		await expect(game.count).toHaveText('0');
		await expect(page.getByTestId('guess')).toHaveCount(0);
	});
});

test.describe('error states', () => {
	test('a referee failure keeps the guess and costs nothing', async ({ page }) => {
		const game = await new GamePage(page).open();
		const text = 'The neighbour did it [mock:overloaded]';
		await game.input.fill(text);
		await game.input.press('Enter');

		const alert = game.feedback.locator('[data-tone="bad"]');
		await expect(alert).toBeVisible();
		await expect(game.input).toHaveValue(text);
		await expect(game.count).toHaveText('0');
		await expect(alert.getByRole('button', { name: 'Try again' })).toBeVisible();

		// Once the referee is back, the same text goes through and is charged once.
		await game.input.fill(WRONG_GUESS);
		await game.input.press('Enter');
		await expect(game.count).toHaveText('1');
	});

	test('an unusable referee answer is treated as a failure, not as a miss', async ({ page }) => {
		const game = await new GamePage(page).open();
		await game.input.fill('Somebody swapped the labels [mock:invalid]');
		await game.input.press('Enter');
		await expect(game.feedback.locator('[data-tone="bad"]')).toBeVisible();
		await expect(game.count).toHaveText('0');
	});

	test('a loading state is shown while the referee decides', async ({ page }) => {
		const game = await new GamePage(page).open();
		// A fresh wording each time: verdicts are cached per mystery and guess.
		await game.input.fill(`${WRONG_GUESS} ${Math.random().toString(36).slice(2, 8)} [mock:slow]`);
		await game.input.press('Enter');
		await expect(page.getByTestId('guess-submit')).toBeDisabled();
		await expect(page.getByTestId('guess-submit')).toContainText('Judging');
		await expect(game.feedback).toContainText('The referee is reading your guess');
		await expect(game.count).toHaveText('1', { timeout: 20_000 });
	});

	test('losing the connection shows a retry instead of a blank page', async ({ page }) => {
		await page.route('**/api/v1/mysteries/today', (route) => route.abort('connectionrefused'));
		await page.goto('/');
		await expect(page.getByRole('heading', { name: "We couldn't load the mystery" })).toBeVisible();
		await page.unroute('**/api/v1/mysteries/today');
		await page.getByRole('button', { name: 'Try again' }).click();
		await expect(page.getByTestId('game')).toBeVisible();
	});

	test('being rate limited is explained to the player', async ({ page }) => {
		const game = await new GamePage(page).open();
		await page.route('**/api/v1/mysteries/*/guesses', (route) =>
			route.fulfill({
				status: 429,
				contentType: 'application/json',
				headers: { 'Retry-After': '30' },
				body: JSON.stringify({ error: { code: 'rate_limited', message: 'You are guessing too quickly. Please wait a moment.', retry_after: 30 } })
			})
		);
		await game.input.fill(WRONG_GUESS);
		await game.input.press('Enter');
		await expect(game.feedback).toContainText(/too quickly|wait/i);
		await expect(game.input).toHaveValue(WRONG_GUESS);
		await expect(game.count).toHaveText('0');
	});

	test('unknown pages show a helpful not-found page', async ({ page }) => {
		await page.goto('/this-page-does-not-exist');
		await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
		await expect(page.getByRole('link', { name: /today/i }).first()).toBeVisible();
	});
});
