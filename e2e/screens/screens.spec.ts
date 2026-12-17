import { mkdirSync } from 'node:fs';
import { expect, test, type Browser, type BrowserContext, type Page } from '@playwright/test';
import { GamePage, PASSWORD, WRONG_GUESS, answers, login, register, run } from '../tests/helpers';

const OUT = new URL('../../docs/screenshots/', import.meta.url).pathname;
mkdirSync(OUT, { recursive: true });

const sizes = {
	mobile: { width: 390, height: 844, isMobile: true, hasTouch: true },
	tablet: { width: 820, height: 1180, isMobile: false, hasTouch: true },
	desktop: { width: 1440, height: 900, isMobile: false, hasTouch: false }
} as const;
type Size = keyof typeof sizes;

async function open(browser: Browser, size: Size, scheme: 'dark' | 'light' = 'dark'): Promise<{ context: BrowserContext; page: Page }> {
	const s = sizes[size];
	const context = await browser.newContext({
		viewport: { width: s.width, height: s.height },
		isMobile: s.isMobile,
		hasTouch: s.hasTouch,
		deviceScaleFactor: size === 'mobile' ? 2 : 1,
		colorScheme: scheme,
		reducedMotion: 'reduce',
		locale: 'en-GB',
		timezoneId: 'Europe/Amsterdam'
	});
	return { context, page: await context.newPage() };
}

async function shot(page: Page, name: string, fullPage = false): Promise<void> {
	await page.evaluate(() => document.fonts.ready);
	if (fullPage) await page.evaluate(() => window.scrollTo(0, 0));
	await page.waitForTimeout(250);
	await page.screenshot({ path: `${OUT}${name}.jpg`, type: "jpeg", quality: 82, fullPage });
}

test('populate the leaderboard with a few players', async ({ browser }) => {
	const players: [string, number][] = [
		['marlowe', 0],
		['nancy-d', 1],
		['poirot_fan', 1],
		['columbo', 3],
		['fletcher', 5]
	];
	for (const [name, misses] of players) {
		const context = await browser.newContext();
		const page = await context.newPage();
		await register(page, `${name}${Math.random().toString(36).slice(2, 5)}`.slice(0, 20));
		const game = await new GamePage(page).open();
		for (let i = 0; i < misses; i++) await game.guess(`${WRONG_GUESS} number ${i + 1}`);
		await game.solve();
		await context.close();
	}
});

for (const size of Object.keys(sizes) as Size[]) {
	test(`player screens — ${size}`, async ({ browser }) => {
		const { context, page } = await open(browser, size);
		const game = await new GamePage(page).open();
		await shot(page, `${size}-01-daily-new`);

		const list = answers(await game.title());
		await game.guess('The thermostat was broken and someone came to repair it');
		await game.guess(list[0]);
		await game.guess(WRONG_GUESS);
		await page.evaluate(() => window.scrollTo(0, 0));
		await shot(page, `${size}-02-daily-in-progress`, true);

		await page.getByTestId('give-up').click();
		await expect(page.getByRole('dialog', { name: 'Give up on this mystery?' })).toBeVisible();
		await shot(page, `${size}-03-give-up-dialog`);
		await page.getByTestId('give-up-cancel').click();

		await game.solve();
		await page.getByTestId('result').scrollIntoViewIfNeeded();
		await shot(page, `${size}-04-solved`, true);

		await page.goto('/leaderboard');
		await expect(page.getByTestId('board-date')).toBeVisible();
		await page.getByTestId('alias-input').fill({ mobile: 'night owl', tablet: 'Miss M.', desktop: 'the_gardener' }[size]);
		await page.getByTestId('alias-save').click();
		await expect(page.locator('[data-testid="board-row"][data-me="true"]')).toBeVisible();
		await shot(page, `${size}-05-leaderboard`);

		await page.goto('/archive/3');
		const old = new GamePage(page);
		await expect(old.game).toBeVisible();
		await old.guess(WRONG_GUESS);
		await page.goto('/archive/2');
		await expect(old.game).toBeVisible();
		await old.solve();
		await page.goto('/archive');
		await expect(page.getByTestId('archive-list')).toBeVisible();
		await shot(page, `${size}-06-archive`);

		await page.goto('/stats');
		await expect(page.getByTestId('stats')).toBeVisible();
		await shot(page, `${size}-07-statistics`, true);

		await page.goto('/how-to-play');
		await expect(page.getByTestId('game')).toBeVisible();
		await shot(page, `${size}-08-how-to-play`, true);

		await page.goto('/register');
		await expect(page.getByTestId('register-form')).toBeVisible();
		await shot(page, `${size}-09-register`);

		if (size === 'mobile') {
			await page.goto('/');
			await expect(page.getByTestId('game')).toBeVisible();
			await page.getByTestId('menu-button').click();
			await expect(page.getByRole('dialog', { name: 'Menu' })).toBeVisible();
			await shot(page, `${size}-10-menu`);
		}
		await context.close();
	});
}

test('light theme', async ({ browser }) => {
	for (const size of ['mobile', 'desktop'] as Size[]) {
		const { context, page } = await open(browser, size, 'light');
		const game = await new GamePage(page).open();
		const list = answers(await game.title());
		await game.guess(WRONG_GUESS);
		await game.guess(list[1]);
		await page.evaluate(() => window.scrollTo(0, 0));
		await shot(page, `${size}-11-light-in-progress`, true);
		await game.solve();
		await page.getByTestId('result').scrollIntoViewIfNeeded();
		await shot(page, `${size}-12-light-solved`);
		await context.close();
	}
});

test('account and administration — desktop', async ({ browser }) => {
	const { context, page } = await open(browser, 'desktop');
	const { username } = await register(page, 'holmes' + Math.random().toString(36).slice(2, 6));
	await page.goto('/account');
	await expect(page.getByTestId('account-username')).toHaveText(username);
	await shot(page, 'desktop-13-account', true);
	await page.getByTestId('logout').click();

	const { admin } = run();
	await login(page, admin.username, admin.password);
	await expect(page.getByTestId('account-link')).toContainText(admin.username);
	for (const [path, name, ready] of [
		['/admin', '14-admin-overview', 'Mystery buffer'],
		['/admin/mysteries', '15-admin-mysteries', 'Mysteries'],
		['/admin/schedule', '16-admin-schedule', 'Schedule'],
		['/admin/ai', '17-admin-ai', 'Current configuration'],
		['/admin/jobs', '18-admin-jobs', 'Generation jobs']
	]) {
		await page.goto(path);
		await expect(page.getByRole('heading', { name: ready }).first()).toBeVisible();
		await expect(page.locator('[aria-busy="true"]')).toHaveCount(0);
		await shot(page, `desktop-${name}`, true);
	}
	await page.goto('/admin/mysteries?status=pending_review');
	const first = page.getByTestId('admin-mysteries').getByRole('link').first();
	await expect(first).toBeVisible({ timeout: 60_000 });
	await first.click();
	await expect(page.getByTestId('mystery-status')).toBeVisible();
	await shot(page, 'desktop-19-admin-review', true);
	expect(PASSWORD).toBeTruthy();
	await context.close();
});
