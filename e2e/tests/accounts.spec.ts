import { expect, test } from '@playwright/test';
import { GamePage, PASSWORD, WRONG_GUESS, answers, login, register, uniqueName, waitForMail } from './helpers';

test.describe('accounts', () => {
	test('registering keeps the progress made as a guest', async ({ page }) => {
		const game = await new GamePage(page).open();
		const list = answers(await game.title());
		await game.guess(WRONG_GUESS);
		await game.guess(list[0]);

		const { username } = await register(page);
		await game.open();
		await expect(game.count).toHaveText('2');
		await expect(game.discovered()).toHaveCount(1);

		await page.goto('/account');
		await expect(page.getByTestId('account-username')).toHaveText(username);
	});

	test('progress follows the account to another device', async ({ page, browser }) => {
		const { username } = await register(page);
		const game = await new GamePage(page).open();
		const list = answers(await game.title());
		await game.guess(list[2]);
		await game.guess(WRONG_GUESS);

		// A second, completely separate browser signs in to the same account.
		const other = await browser.newContext();
		const phone = await other.newPage();
		await login(phone, username);
		await expect(phone.getByTestId('account-link')).toContainText(username);
		const there = await new GamePage(phone).open();
		await expect(there.count).toHaveText('2');
		await expect(there.discovered()).toHaveCount(1);

		// A guess on the second device shows up on the first after a reload.
		await there.guess(list[0]);
		await page.reload();
		await expect(game.count).toHaveText('3');
		await expect(game.discovered()).toHaveCount(2);
		await other.close();
	});

	test('signing in merges guest progress without overwriting the account', async ({ page, browser }) => {
		// The account already has an attempt on today's mystery…
		const { username } = await register(page);
		const mine = await new GamePage(page).open();
		await mine.guess(WRONG_GUESS);

		// …and a guest on another device plays today's mystery and an old one.
		const other = await browser.newContext();
		const tablet = await other.newPage();
		const guest = await new GamePage(tablet).open();
		await guest.solve();
		await guest.open('/archive/1');
		await guest.solve();

		await login(tablet, username);
		await expect(tablet.getByTestId('account-link')).toContainText(username);

		// Where both played, the account's own attempt stands: a second try as a
		// guest can never replace it.
		await guest.open();
		await expect(guest.game).toHaveAttribute('data-status', 'in_progress');
		await expect(guest.count).toHaveText('1');
		// Progress the account did not have yet comes along.
		await guest.open('/archive/1');
		await expect(guest.game).toHaveAttribute('data-status', 'solved');
		await other.close();
	});

	test('signing out and back in, by username or by email', async ({ page }) => {
		const { username, email } = await register(page);
		await page.goto('/account');
		await page.getByTestId('logout').click();
		await expect(page.getByTestId('login-link')).toBeVisible();

		await login(page, username, 'not-the-right-password');
		await expect(page.getByTestId('login-form')).toContainText('That username or password is not correct.');

		await login(page, email);
		await expect(page.getByTestId('account-link')).toContainText(username);
	});

	test('unknown accounts and wrong passwords give the same answer', async ({ page }) => {
		const { username } = await register(page);
		await page.goto('/account');
		await page.getByTestId('logout').click();

		await login(page, username, 'wrong-password-123');
		const wrongPassword = await page.getByTestId('login-form').getByRole('alert').innerText();
		await login(page, uniqueName('ghost'), 'wrong-password-123');
		const unknownUser = await page.getByTestId('login-form').getByRole('alert').innerText();
		expect(unknownUser).toBe(wrongPassword);
	});

	test('registration explains what is wrong with the form', async ({ page }) => {
		const taken = await register(page);
		await page.goto('/account');
		await page.getByTestId('logout').click();

		await page.goto('/register');
		const form = page.getByTestId('register-form');
		await form.getByLabel('Username').fill(taken.username);
		await form.getByLabel('Email').fill(`${uniqueName()}@e2e.test`);
		await form.getByLabel('Password').fill(PASSWORD);
		await form.getByRole('button', { name: /create/i }).click();
		await expect(form).toContainText(/taken|already/i);
		await expect(page.getByTestId('login-link')).toBeVisible();
	});

	test('changing the password', async ({ page }) => {
		const { username } = await register(page);
		await page.goto('/account');
		const form = page.getByTestId('password-form');

		await form.getByLabel('Current password').fill('this-is-not-my-password');
		await form.getByLabel('New password').fill('a-brand-new-password-42');
		await form.getByRole('button', { name: 'Change password' }).click();
		await expect(form).toContainText(/current password|incorrect|wrong/i);

		await form.getByLabel('Current password').fill(PASSWORD);
		await form.getByLabel('New password').fill('a-brand-new-password-42');
		await form.getByRole('button', { name: 'Change password' }).click();
		await expect(page.getByRole('status').filter({ hasText: 'Password changed' })).toBeVisible();

		await page.getByTestId('logout').click();
		await login(page, username, PASSWORD);
		await expect(page.getByTestId('login-form').getByRole('alert')).toBeVisible();
		await login(page, username, 'a-brand-new-password-42');
		await expect(page.getByTestId('account-link')).toContainText(username);
	});

	test('resetting a forgotten password by email', async ({ page, request }) => {
		const { username, email } = await register(page);
		await page.goto('/account');
		await page.getByTestId('logout').click();

		await page.goto('/forgot-password');
		await page.getByTestId('forgot-form').getByLabel('Email').fill(email);
		await page.getByRole('button', { name: 'Send reset link' }).click();
		await expect(page.getByText("If an account exists for that address")).toBeVisible();

		const mail = await waitForMail(request, email, /password/i);
		const link = mail.body.match(/https?:\/\/\S+\/reset-password#token=[\w-]+/)?.[0];
		expect(link, 'reset link in the email').toBeTruthy();
		// The token travels in the URL fragment, which is never sent to a server.
		expect(new URL(link!).search).toBe('');

		await page.goto(new URL(link!).pathname + new URL(link!).hash);
		await page.getByTestId('reset-form').getByLabel('New password').fill('fresh-new-password-77');
		await page.getByTestId('reset-form').getByRole('button').click();
		await expect(page).toHaveURL(/\/login$/);

		await login(page, username, 'fresh-new-password-77');
		await expect(page.getByTestId('account-link')).toContainText(username);

		// A reset link works exactly once.
		const again = await page.context().browser()!.newContext();
		const second = await again.newPage();
		await second.goto(new URL(link!).pathname + new URL(link!).hash);
		await second.getByTestId('reset-form').getByLabel('New password').fill('another-password-88');
		await second.getByTestId('reset-form').getByRole('button').click();
		await expect(second.getByTestId('reset-form')).toContainText(/expired|invalid|already been used/i);
		await again.close();
	});

	test('verifying the email address with the link from the mail', async ({ page, request }) => {
		const { email } = await register(page);
		await page.goto('/account');
		await expect(page.getByText('Not verified')).toBeVisible();
		await page.getByRole('button', { name: 'Send verification email' }).click();
		await expect(page.getByText('Verification email sent.')).toBeVisible();

		const mail = await waitForMail(request, email, /confirm your email/i);
		const link = mail.body.match(/https?:\/\/\S+\/verify-email#token=[\w-]+/)?.[0];
		expect(link, 'verification link in the email').toBeTruthy();
		expect(new URL(link!).search).toBe('');

		await page.goto(new URL(link!).pathname + new URL(link!).hash);
		await expect(page.getByText('Your email address is verified.')).toBeVisible();
		// The token is removed from the address bar as soon as it has been read.
		expect(new URL(page.url()).hash).toBe('');
		await page.goto('/account');
		await expect(page.getByText('Verified', { exact: true })).toBeVisible();
		await expect(page.getByText('Not verified')).toHaveCount(0);

		// A used link does not work a second time.
		await page.goto(new URL(link!).pathname + new URL(link!).hash);
		await expect(page.getByRole('link', { name: 'Open your account' })).toBeVisible();

		// Once verified, the account page no longer offers to send another link.
		await page.goto('/account');
		await expect(page.getByTestId('account-username')).toBeVisible();
		await expect(page.getByRole('button', { name: 'Send verification email' })).toHaveCount(0);
	});

	test('asking for a reset never reveals whether an address is registered', async ({ page }) => {
		await page.goto('/forgot-password');
		await page.getByTestId('forgot-form').getByLabel('Email').fill(`${uniqueName('nobody')}@e2e.test`);
		await page.getByRole('button', { name: 'Send reset link' }).click();
		await expect(page.getByText("If an account exists for that address")).toBeVisible();
	});

	test('deleting the account removes it for good', async ({ page }) => {
		const { username } = await register(page);
		const game = await new GamePage(page).open();
		await game.solve();

		await page.goto('/account');
		await page.getByTestId('delete-account').click();
		const dialog = page.getByRole('dialog', { name: 'Delete your account?' });
		await dialog.getByLabel('Password', { exact: true }).fill('not-my-password-1');
		await page.getByTestId('delete-confirm').click();
		await expect(dialog).toContainText(/password/i);
		await expect(dialog).toBeVisible();

		await dialog.getByLabel('Password', { exact: true }).fill(PASSWORD);
		await page.getByTestId('delete-confirm').click();
		await expect(page.getByTestId('login-link')).toBeVisible();

		await login(page, username);
		await expect(page.getByTestId('login-form').getByRole('alert')).toBeVisible();

		// The deleted player's result is gone from the leaderboard as well.
		await page.goto('/leaderboard');
		await expect(page.getByRole('heading', { level: 1, name: 'Leaderboard' })).toBeVisible();
		await expect(page.getByText(username, { exact: true })).toHaveCount(0);
	});

	test('the account page invites guests to sign up', async ({ page }) => {
		await page.goto('/account');
		await expect(page.getByTestId('guest-account')).toBeVisible();
		await expect(page.getByRole('link', { name: 'Create an account' })).toBeVisible();
	});

	test('sessions live in an HttpOnly cookie, never in browser storage', async ({ page, context }) => {
		await register(page);
		const cookies = await context.cookies();
		const sessionCookie = cookies.find((c) => c.httpOnly);
		expect(sessionCookie, 'an HttpOnly session cookie').toBeTruthy();
		expect(sessionCookie!.sameSite).toBe('Lax');
		const stored = await page.evaluate(() => JSON.stringify({ ...localStorage }) + JSON.stringify({ ...sessionStorage }));
		expect(stored).not.toContain(sessionCookie!.value);
		expect(stored).not.toContain(PASSWORD);
	});
});
