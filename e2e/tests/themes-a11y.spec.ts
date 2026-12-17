import AxeBuilder from '@axe-core/playwright';
import { expect, test } from '@playwright/test';
import { GamePage, WRONG_GUESS, answers, register } from './helpers';

test.describe('themes', () => {
	test('follows the system preference and remembers a manual choice', async ({ browser }) => {
		for (const scheme of ['dark', 'light'] as const) {
			const context = await browser.newContext({ colorScheme: scheme });
			const page = await context.newPage();
			await new GamePage(page).open();
			await expect(page.locator('html')).toHaveAttribute('data-theme', scheme);
			await context.close();
		}

		const context = await browser.newContext({ colorScheme: 'dark' });
		const page = await context.newPage();
		await new GamePage(page).open();
		const background = () => page.evaluate(() => getComputedStyle(document.documentElement).getPropertyValue('--bg').trim());
		const dark = await background();

		await page.getByRole('button', { name: 'Switch to light theme' }).click();
		await expect(page.locator('html')).toHaveAttribute('data-theme', 'light');
		const light = await background();
		expect(light).toBeTruthy();
		expect(light).not.toBe(dark);

		// The choice is applied before the first paint on the next visit.
		await page.reload();
		await expect(page.locator('html')).toHaveAttribute('data-theme', 'light');
		await expect(page.getByRole('button', { name: 'Switch to dark theme' })).toBeVisible();
		await context.close();
	});
});

const pages: [string, string][] = [
	['/', 'daily mystery'],
	['/archive', 'archive'],
	['/leaderboard', 'leaderboard'],
	['/stats', 'statistics'],
	['/how-to-play', 'how to play'],
	['/login', 'sign in'],
	['/register', 'register'],
	['/about', 'about'],
	['/privacy', 'privacy'],
	['/terms', 'terms']
];

test.describe('accessibility', () => {
	for (const scheme of ['dark', 'light'] as const) {
		test(`no WCAG A/AA violations on any page (${scheme} theme)`, async ({ browser }) => {
			test.setTimeout(120_000);
			const context = await browser.newContext({ colorScheme: scheme, reducedMotion: 'reduce' });
			const page = await context.newPage();
			for (const [path, name] of pages) {
				await page.goto(path);
				await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
				await expect(page.locator('[aria-busy="true"]')).toHaveCount(0);
				const results = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa']).analyze();
				const summary = results.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(' | ')}`);
				expect(summary, `${name} (${scheme})`).toEqual([]);
			}
			await context.close();
		});
	}

	for (const scheme of ['dark', 'light'] as const) {
		test(`a game in progress, the give-up dialog and a result have no violations (${scheme} theme)`, async ({ browser }) => {
			const context = await browser.newContext({ colorScheme: scheme, reducedMotion: 'reduce' });
			const page = await context.newPage();
			const check = async (what: string) => {
				const results = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa']).analyze();
				const summary = results.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(' | ')}`);
				expect(summary, `${what} (${scheme})`).toEqual([]);
			};
			const game = await new GamePage(page).open();
			const [first] = answers(await game.title());
			await game.guess(WRONG_GUESS);
			await game.guess(first);
			await check('game in progress');

			await page.getByTestId('give-up').click();
			await expect(page.getByRole('dialog', { name: 'Give up on this mystery?' })).toBeVisible();
			await check('give-up dialog');
			await page.getByTestId('give-up-cancel').click();

			await game.solve();
			await check('solved game');

			await page.goto('/leaderboard');
			await expect(page.getByTestId('board-date')).toBeVisible();
			await check('leaderboard after solving');
			await page.goto('/stats');
			await expect(page.getByTestId('stats')).toBeVisible();
			await check('statistics after solving');
			await context.close();
		});
	}

	test('the whole game can be played from the keyboard', async ({ page }) => {
		const game = await new GamePage(page).open();

		// The first Tab stop is a skip link that jumps past the navigation.
		await page.keyboard.press('Tab');
		const skip = page.getByRole('link', { name: 'Skip to content' });
		await expect(skip).toBeFocused();
		await page.keyboard.press('Enter');
		await expect(page).toHaveURL(/#main$/);

		// Type a guess and send it with Enter; focus returns to the field.
		await game.input.focus();
		await page.keyboard.type(WRONG_GUESS);
		await page.keyboard.press('Enter');
		await expect(game.count).toHaveText('1');
		await expect(game.input).toBeFocused();

		// The give-up dialog traps focus and closes with Escape.
		await page.getByTestId('give-up').focus();
		await page.keyboard.press('Enter');
		const dialog = page.getByRole('dialog', { name: 'Give up on this mystery?' });
		await expect(dialog).toBeVisible();
		await expect(page.getByTestId('give-up-cancel')).toBeFocused();
		for (let i = 0; i < 6; i++) {
			await page.keyboard.press('Tab');
			// A modal dialog makes the rest of the page inert: focus is either in
			// the dialog or has left the document for the browser's own controls.
			const where = await page.evaluate(() => {
				const el = document.activeElement;
				if (!el || el === document.body) return 'browser';
				return el.closest('dialog[open]') ? 'dialog' : 'page';
			});
			expect(where, 'focus never reaches the page behind the dialog').not.toBe('page');
		}
		await page.keyboard.press('Escape');
		await expect(dialog).toBeHidden();
		await expect(game.game).toHaveAttribute('data-status', 'in_progress');
	});

	test('the referee\'s answer is announced to screen readers', async ({ page }) => {
		const game = await new GamePage(page).open();
		await expect(game.feedback).toHaveAttribute('aria-live', 'polite');
		await game.guess(WRONG_GUESS);
		await expect(game.feedback).toContainText('No new discoveries.');
		// Each logged guess also carries its outcome as text, not only as colour.
		await expect(page.getByTestId('guess').first().locator('.sr-only')).toHaveText('No new discoveries.');
	});

	test('focus is visible and every control has a name', async ({ page }) => {
		await new GamePage(page).open();
		await page.getByTestId('guess-submit').focus();
		const outline = await page.getByTestId('guess-submit').evaluate((el) => {
			const s = getComputedStyle(el);
			return s.outlineStyle !== 'none' || s.boxShadow !== 'none';
		});
		expect(outline).toBe(true);
		const unnamed = await page.evaluate(() =>
			[...document.querySelectorAll('button, a[href], input, select, textarea')]
				.filter((el) => !(el.textContent?.trim() || el.getAttribute('aria-label') || el.getAttribute('title') || (el as HTMLInputElement).labels?.length))
				.map((el) => el.outerHTML.slice(0, 80))
		);
		expect(unnamed).toEqual([]);
	});

	test('animations are switched off when the visitor asks for reduced motion', async ({ browser }) => {
		const context = await browser.newContext({ reducedMotion: 'reduce' });
		const page = await context.newPage();
		const game = await new GamePage(page).open();
		await game.guess(WRONG_GUESS);
		const longest = await page.evaluate(() =>
			Math.max(0, ...document.getAnimations().map((a) => Number(a.effect?.getComputedTiming().duration ?? 0)))
		);
		expect(longest).toBeLessThanOrEqual(50);
		await context.close();
	});

	test('account forms label their fields and report errors accessibly', async ({ page }) => {
		await register(page);
		await page.goto('/account');
		const form = page.getByTestId('password-form');
		await form.getByLabel('Current password').fill('definitely-wrong-password');
		await form.getByLabel('New password').fill('a-long-enough-password');
		await form.getByRole('button', { name: 'Change password' }).click();
		const field = form.getByLabel('Current password');
		await expect(field).toHaveAttribute('aria-invalid', 'true');
		const describedBy = await field.getAttribute('aria-describedby');
		expect(describedBy).toBeTruthy();
	});
});
