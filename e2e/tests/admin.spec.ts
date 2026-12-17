import { expect, test, type Page } from '@playwright/test';
import { login, register, run, seeds } from './helpers';

// The administration tests change shared state (the review queue and the
// schedule), so they run one after another.
test.describe.configure({ mode: 'serial' });

async function signInAsAdmin(page: Page): Promise<void> {
	const { admin } = run();
	await login(page, admin.username, admin.password);
	await expect(page.getByTestId('account-link')).toContainText(admin.username);
}

function isoDate(daysAhead: number): string {
	const now = new Date();
	const parts = new Intl.DateTimeFormat('en-CA', { timeZone: 'Europe/Amsterdam', year: 'numeric', month: '2-digit', day: '2-digit' }).format(
		new Date(now.getTime() + daysAhead * 86_400_000)
	);
	return parts;
}

test.describe('administration', () => {
	test('is closed to guests and ordinary players, in the interface and in the API', async ({ page, request }) => {
		await page.goto('/admin');
		await expect(page.getByTestId('admin-denied')).toBeVisible();
		await expect(page.getByTestId('admin')).toHaveCount(0);

		await register(page);
		await page.goto('/admin/mysteries');
		await expect(page.getByTestId('admin-denied')).toBeVisible();

		for (const path of ['/api/v1/admin/overview', '/api/v1/admin/mysteries', '/api/v1/admin/ai-usage', '/api/v1/admin/jobs', '/api/v1/admin/audit']) {
			const anonymous = await request.get(path);
			expect([401, 403], path).toContain(anonymous.status());
			const member = await page.request.get(path);
			expect(member.status(), path).toBe(403);
			const body = await member.text();
			for (const s of seeds) expect(body).not.toContain(s.fragments[0].body);
		}
	});

	test('overview shows the buffer, background tasks and the mock warning', async ({ page }) => {
		await signInAsAdmin(page);
		await page.goto('/admin');
		await expect(page.getByTestId('admin')).toBeVisible();
		await expect(page.getByRole('heading', { name: 'Mystery buffer' })).toBeVisible();
		await expect(page.getByRole('heading', { name: 'Background tasks' })).toBeVisible();
		await expect(page.getByTestId('alerts')).toContainText(/mock/i);
		for (const task of ['Assign mysteries to dates', 'Lock published mysteries', 'Refill the buffer']) {
			await expect(page.getByTestId('admin')).toContainText(task);
		}
	});

	test('generate, test, approve and schedule a mystery', async ({ page }) => {
		test.setTimeout(120_000);
		await signInAsAdmin(page);
		await page.goto('/admin/mysteries');
		await page.getByTestId('generate-open').click();
		const dialog = page.getByRole('dialog', { name: 'Generate mysteries' });
		await dialog.getByLabel('Category').selectOption({ index: 1 });
		await dialog.getByLabel('Editor instructions (optional)').fill('Keep it suitable for a general audience.');
		await page.getByTestId('generate-submit').click();
		await expect(page.getByRole('status').filter({ hasText: 'Generation job queued' })).toBeVisible();

		// The job runs in the background worker: draft, blind solve, critique.
		await page.goto('/admin/jobs');
		const done = page.locator('[data-testid="jobs"] tr[data-status="succeeded"]').filter({ hasText: 'Manual' });
		await expect(done.first()).toBeVisible({ timeout: 60_000 });
		await done.first().getByRole('link').click();

		await expect(page.getByTestId('mystery-status')).toHaveText('Needs review');
		await expect(page.getByRole('heading', { name: 'Quality assessment' })).toBeVisible();
		await expect(page.getByRole('heading', { name: "Player's view" })).toBeVisible();
		await expect(page.getByText('Approve the mystery before scheduling it.')).toBeVisible();

		// Try the referee on it without touching any player's data.
		await page.getByTestId('test-guess-input').fill('Aliens abducted everyone involved');
		await page.getByTestId('test-guess-submit').click();
		await expect(page.getByTestId('test-guess-result')).toContainText('Identified: none');

		await page.getByTestId('approve').click();
		await expect(page.getByTestId('mystery-status')).toHaveText(/Approved|Scheduled/);

		// Pin it to a date well beyond the automatically filled days.
		const date = isoDate(40);
		await page.getByTestId('schedule-date').fill(date);
		await page.getByTestId('schedule-save').click();
		await expect(page.getByTestId('mystery-status')).toHaveText('Scheduled');
		await expect(page.getByText(/Scheduled for/)).toBeVisible();

		const title = await page.getByRole('heading', { level: 1 }).innerText();
		await page.goto('/admin/schedule');
		await expect(page.getByTestId('schedule')).toContainText(title);

		// A scheduled, unpublished mystery is still invisible to the public.
		const archive = await (await page.request.get('/api/v1/archive?page_size=50')).text();
		expect(archive).not.toContain(title);

		await page.goto('/admin/audit');
		await expect(page.getByTestId('audit')).toContainText('mystery.approve');
		await expect(page.getByTestId('audit')).toContainText('mystery.schedule');
	});

	test('reject a mystery with a reason', async ({ page }) => {
		test.setTimeout(120_000);
		await signInAsAdmin(page);
		await page.goto('/admin/mysteries?status=pending_review');
		// The buffer worker has drafted mysteries that are waiting for review.
		const first = page.getByTestId('admin-mysteries').getByRole('link').first();
		await expect(first).toBeVisible({ timeout: 60_000 });
		const title = await first.innerText();
		await first.click();
		await expect(page.getByRole('heading', { level: 1, name: title })).toBeVisible();

		await page.getByTestId('reject-open').click();
		await page.getByLabel('Reason (kept in the audit log)').fill('Too similar to an earlier case.');
		await page.getByTestId('reject-confirm').click();
		await expect(page.getByTestId('mystery-status')).toHaveText('Rejected');
		await expect(page.getByRole('alert').filter({ hasText: 'Too similar to an earlier case.' })).toBeVisible();
		await expect(page.getByText('Approve the mystery before scheduling it.')).toBeVisible();

		await page.goto('/admin/mysteries?status=rejected');
		await expect(page.getByTestId('admin-mysteries')).toContainText(title);
	});

	test('write a mystery by hand and see validation problems', async ({ page }) => {
		await signInAsAdmin(page);
		await page.goto('/admin/mysteries/new');
		const form = page.getByTestId('mystery-form');
		const save = form.getByRole('button', { name: 'Save for review' });
		await form.getByLabel('Title').fill('The Unlit Lighthouse');
		await form.getByLabel('Story (what the player sees)').fill('A keeper switches off the lighthouse lamp, and a ship is saved.');
		await form.getByLabel('Question').fill('How could darkness save the ship?');
		await form.getByLabel('Premise summary (internal, used to avoid repeats)').fill('A keeper darkens the lamp because wreckers had moved the channel markers.');
		const parts = [
			[
				'Wreckers from the village across the bay had secretly rowed out at dusk and moved the harbour markers, so that anyone steering by the lighthouse lamp would now be led straight onto the rocks instead of into the channel.',
				'Someone had moved the harbour markers so the light led ships onto the rocks'
			],
			[
				'The keeper noticed that the markers were in the wrong place when the tide went out that afternoon, but the storm had already cut the telephone line and there was no way to warn the harbour master or the approaching ship.',
				'The keeper noticed the markers had been moved but could not warn anyone'
			],
			[
				'With the lamp dark, the captain of the approaching ship could not see the entrance at all, so he dropped anchor in deep water and waited for dawn instead of steering in, which kept the ship away from the rocks.',
				'Without the light the ship stopped and waited offshore until morning'
			]
		];
		for (let i = 0; i < parts.length; i++) {
			if ((await form.getByLabel('Text revealed to the player').count()) <= i) await form.getByRole('button', { name: 'Add a part' }).click();
			await form.getByLabel('Text revealed to the player').nth(i).fill(parts[i][0]);
			await form.getByLabel('Required facts (one per line)').nth(i).fill(parts[i][1]);
			await form.getByLabel('Evaluation criteria (when does a guess count?)').nth(i).fill(`Counts when the guess states: ${parts[i][1]}.`);
		}

		// The story is too short: the server explains what to fix and nothing is saved.
		await save.click();
		const issues = page.getByTestId('mystery-issues');
		await expect(issues).toBeInViewport();
		await expect(issues).toContainText('aim for 25–65');
		await expect(page).toHaveURL(/\/admin\/mysteries\/new$/);

		await form
			.getByLabel('Story (what the player sees)')
			.fill(
				'On a stormy night a lighthouse keeper deliberately switches off the great lamp. A ship is approaching the harbour in the dark, and because the light is out, everyone on board survives the night.'
			);
		await save.click();
		await expect(page).toHaveURL(/\/admin\/mysteries\/[0-9a-f-]+$/);
		await expect(page.getByRole('heading', { level: 1, name: 'The Unlit Lighthouse' })).toBeVisible();
		await expect(page.getByTestId('mystery-status')).toHaveText('Needs review');

		await page.getByTestId('test-guess-input').fill(parts[1][1]);
		await page.getByTestId('test-guess-submit').click();
		await expect(page.getByTestId('test-guess-result')).toContainText('Identified: 2');
	});

	test('published mysteries are locked', async ({ page }) => {
		await signInAsAdmin(page);
		await page.goto('/admin/mysteries?status=published');
		const first = page.getByTestId('admin-mysteries').getByRole('link').first();
		await first.click();
		await expect(page.getByTestId('mystery-status')).toHaveText('Published');
		await expect(page.getByText('Its content is locked and can no longer be changed.')).toBeVisible();
		await expect(page.getByRole('button', { name: 'Edit', exact: true })).toHaveCount(0);
		await expect(page.getByTestId('revise-open')).toHaveCount(0);
		await expect(page.getByTestId('reject-open')).toHaveCount(0);

		// The API refuses as well, whatever the interface shows.
		const id = page.url().split('/').pop();
		const me = await (await page.request.get('/api/v1/me')).json();
		const res = await page.request.post(`/api/v1/admin/mysteries/${id}/reject`, {
			headers: { 'X-CSRF-Token': me.csrf_token, Origin: new URL(page.url()).origin },
			data: { reason: 'attempt to change history' }
		});
		expect(res.status()).toBe(409);
	});

	test('AI dashboard reports models, usage and configuration', async ({ page }) => {
		await signInAsAdmin(page);
		await page.goto('/admin/ai');
		await expect(page.getByTestId('ai-stats')).toContainText('Spend today');
		await expect(page.getByTestId('ai-stats')).toContainText('Prompt cache hit rate');
		await expect(page.getByTestId('ai-stats')).toContainText('Avg. cost per guess');
		await expect(page.getByTestId('usage-by-model')).toContainText('claude-haiku-5-5');
		await expect(page.getByTestId('usage-by-model')).toContainText('claude-sonnet-5-5');
		const config = page.getByTestId('ai-config');
		await expect(page.getByTestId('admin')).toContainText('Mock provider: requests go to a local simulator');
		await expect(page.getByTestId('admin')).toContainText(/Evaluation fallback\s*disabled/);
		await expect(config).toContainText('claude-sonnet-5-5');
		await expect(config).toContainText('high');
		await expect(config).toContainText('claude-haiku-5-5');
		// The page never shows credentials.
		await expect(page.getByTestId('admin')).not.toContainText(/sk-ant-/);
	});
});
