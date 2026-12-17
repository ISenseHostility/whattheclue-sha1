import { readFileSync } from 'node:fs';
import { expect, type APIRequestContext, type Locator, type Page } from '@playwright/test';

/** Seed mysteries as stored in the repository (development and staging content). */
interface SeedMystery {
	kind?: string;
	title: string;
	story: string;
	question: string;
	fragments: { body: string; required_facts: string[] }[];
}

export const seeds: SeedMystery[] = JSON.parse(
	readFileSync(new URL('../../internal/seed/mysteries.json', import.meta.url), 'utf8')
);

interface RunInfo {
	baseURL: string;
	mailURL: string;
	admin: { username: string; email: string; password: string };
}

/** Throwaway credentials and URLs written by scripts/serve.sh for this run. */
export function run(): RunInfo {
	return JSON.parse(readFileSync(new URL('../.tmp/run.json', import.meta.url), 'utf8'));
}

export function seed(title: string): SeedMystery {
	const found = seeds.find((s) => s.title === title);
	if (!found) throw new Error(`"${title}" is not a seed mystery; the tests only know how to solve seeds`);
	return found;
}

/**
 * One guess per hidden part that the deterministic mock referee accepts: the
 * part's key facts, stated plainly.
 */
export function answers(title: string): string[] {
	return seed(title).fragments.map((f) => f.required_facts.join('. '));
}

/** Every piece of hidden text for a mystery, for leak checks. */
export function secrets(title: string): string[] {
	return seed(title).fragments.flatMap((f) => [f.body, ...f.required_facts]);
}

export const WRONG_GUESS = 'A travelling circus lost an elephant somewhere nearby';
export const PASSWORD = 'correct-horse-battery-staple';

export function uniqueName(prefix = 'u'): string {
	return `${prefix}${Date.now().toString(36)}${Math.random().toString(36).slice(2, 6)}`.slice(0, 20);
}

export class GamePage {
	readonly game: Locator;
	readonly input: Locator;
	readonly feedback: Locator;
	readonly count: Locator;
	readonly fragments: Locator;

	constructor(readonly page: Page) {
		this.game = page.getByTestId('game');
		this.input = page.getByTestId('guess-input');
		this.feedback = page.getByTestId('feedback');
		this.count = page.getByTestId('guess-count');
		this.fragments = page.getByTestId('fragment');
	}

	async open(path = '/'): Promise<this> {
		await this.page.goto(path);
		await expect(this.game).toBeVisible();
		return this;
	}

	title(): Promise<string> {
		return this.page.getByTestId('title').innerText();
	}

	async guessCount(): Promise<number> {
		return Number(await this.count.innerText());
	}

	discovered(): Locator {
		return this.page.locator('[data-testid="fragment"][data-discovered="true"]');
	}

	/** True while the mystery can still be guessed at. */
	async open_(): Promise<boolean> {
		const status = await this.game.getAttribute('data-status');
		return status === 'not_started' || status === 'in_progress';
	}

	/** Types a guess, submits it with Enter and waits for the referee's answer. */
	async guess(text: string): Promise<void> {
		const before = await this.guessCount();
		await this.input.fill(text);
		await this.input.press('Enter');
		await expect.poll(() => this.guessCount()).toBe(before + 1);
		await expect(this.page.getByTestId('guess-submit').or(this.page.getByTestId('result'))).toBeEnabled();
	}

	/** Solves the open mystery with one accepted guess per part. */
	async solve(): Promise<number> {
		const list = answers(await this.title());
		for (const [i, a] of list.entries()) {
			if (!(await this.open_())) break;
			if ((await this.fragments.nth(i).getAttribute('data-discovered')) === 'true') continue;
			await this.guess(a);
		}
		await expect(this.game).toHaveAttribute('data-status', 'solved');
		return list.length;
	}
}

/** Registers an account through the form and waits for the redirect home. */
export async function register(page: Page, username = uniqueName()): Promise<{ username: string; email: string }> {
	const email = `${username}@e2e.test`;
	await page.goto('/register');
	const form = page.getByTestId('register-form');
	await form.getByLabel('Username').fill(username);
	await form.getByLabel('Email').fill(email);
	await form.getByLabel('Password').fill(PASSWORD);
	await form.getByRole('button', { name: /create/i }).click();
	await expect(page.getByTestId('account-link')).toContainText(username);
	return { username, email };
}

export async function login(page: Page, name: string, password = PASSWORD): Promise<void> {
	await page.goto('/login');
	const form = page.getByTestId('login-form');
	await form.getByLabel('Username or email').fill(name);
	await form.getByLabel('Password').fill(password);
	await form.getByRole('button', { name: /sign in/i }).click();
}

interface Mail {
	to: string[];
	subject: string;
	body: string;
}

/** Waits for a message to an address in the development mail catcher. */
export async function waitForMail(request: APIRequestContext, to: string, subject: RegExp): Promise<Mail> {
	const url = `${run().mailURL}/messages?to=${encodeURIComponent(to)}`;
	let found: Mail | undefined;
	await expect
		.poll(
			async () => {
				const res = await request.get(url);
				const list = (await res.json()) as Mail[];
				found = list.reverse().find((m) => subject.test(m.subject));
				return !!found;
			},
			{ message: `mail to ${to} matching ${subject}` }
		)
		.toBe(true);
	return found!;
}

/** Collects browser console errors and Content-Security-Policy violations. */
export function watchConsole(page: Page): string[] {
	const problems: string[] = [];
	page.on('console', (msg) => {
		if (msg.type() === 'error') problems.push(msg.text());
	});
	page.on('pageerror', (err) => problems.push(String(err)));
	return problems;
}
