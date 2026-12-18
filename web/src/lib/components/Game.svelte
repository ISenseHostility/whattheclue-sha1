<script lang="ts">
	import { untrack } from 'svelte';
	import { api, ApiError } from '#lib/api.ts';
	import { longDate, newKey, plural, shortDate } from '#lib/format.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import type { Answer, GameState, GuessResult } from '#lib/types.ts';
	import Countdown from './Countdown.svelte';
	import Dialog from './Dialog.svelte';
	import Difficulty from './Difficulty.svelte';
	import Icon from './Icon.svelte';
	import Notice from './Notice.svelte';

	interface Props {
		/** "today", "tutorial" or a mystery number. */
		target: 'today' | 'tutorial' | number;
		/** Example guesses offered as one-tap suggestions (tutorial). */
		suggestions?: string[];
	}
	let { target, suggestions = [] }: Props = $props();

	type Tone = 'good' | 'warm' | 'neutral' | 'warn' | 'bad';

	const answerLabel: Record<Answer, string> = { yes: 'Yes', no: 'No', irrelevant: "Doesn't matter" };

	let game = $state<GameState | null>(null);
	let loading = $state(true);
	let loadError = $state<ApiError | null>(null);
	let text = $state('');
	let submitting = $state(false);
	let feedback = $state<{ tone: Tone; text: string } | null>(null);
	let fresh = $state<number[]>([]);
	let nudge = $state(false);
	let giveUpOpen = $state(false);
	let givingUp = $state(false);
	let resetting = $state(false);
	let copied = $state(false);
	let rolledOver = $state(false);
	let input = $state<HTMLTextAreaElement | null>(null);

	// A guess keeps its idempotency key until it is accepted, so retrying after
	// a network or referee failure can never be charged twice.
	let pending: { text: string; key: string } | null = null;

	const done = $derived(game?.status === 'solved' || game?.status === 'gave_up');
	const max = $derived(game?.max_guess_length ?? 300);
	const canShare = typeof navigator !== 'undefined' && typeof navigator.share === 'function';
	const mutRef = $derived(game ? (game.kind === 'tutorial' ? 'tutorial' : String(game.number)) : '');
	const draftKey = $derived(game ? `wtc-draft:${game.kind === 'tutorial' ? 'tutorial' : game.number}` : '');

	$effect(() => {
		const t = target;
		untrack(() => void load(t));
	});

	async function load(t: Props['target'], quiet = false) {
		if (!quiet) {
			loading = true;
			game = null;
			feedback = null;
			fresh = [];
			text = '';
			pending = null;
			rolledOver = false;
		}
		loadError = null;
		try {
			const next = await api.get<GameState>(`/mysteries/${t}`);
			game = next;
			if (!quiet) {
				try {
					text = sessionStorage.getItem(`wtc-draft:${next.kind === 'tutorial' ? 'tutorial' : next.number}`) ?? '';
				} catch {
					text = '';
				}
			}
		} catch (err) {
			if (err instanceof ApiError) loadError = err;
			else throw err;
		} finally {
			loading = false;
		}
	}

	function saveDraft() {
		if (!draftKey) return;
		try {
			if (text.trim()) sessionStorage.setItem(draftKey, text);
			else sessionStorage.removeItem(draftKey);
		} catch {
			// Storage unavailable: drafts just don't survive a reload.
		}
	}

	function shake() {
		nudge = false;
		requestAnimationFrame(() => (nudge = true));
	}

	async function submit(e?: Event) {
		e?.preventDefault();
		if (!game || submitting || done) return;
		const clean = text.trim().replace(/\s+/g, ' ');
		if ([...clean].length < 3) {
			feedback = { tone: 'warn', text: 'Write a little more — a guess needs at least three characters.' };
			shake();
			input?.focus();
			return;
		}
		if ([...clean].length > max) {
			feedback = { tone: 'warn', text: `That guess is too long. Keep it under ${max} characters.` };
			shake();
			return;
		}
		if (!pending || pending.text !== clean) pending = { text: clean, key: newKey() };
		submitting = true;
		feedback = null;
		const before = new Set(game.fragments.filter((f) => f.discovered).map((f) => f.position));
		try {
			const res = await api.post<GuessResult>(
				`/mysteries/${mutRef}/guesses`,
				{ guess: clean, idempotency_key: pending.key },
				{ timeoutMs: 75_000 }
			);
			fresh = res.state.fragments.filter((f) => f.discovered && !before.has(f.position)).map((f) => f.position);
			game = res.state;
			feedback = {
				tone: res.guess.outcome === 'discovered' ? 'good' : res.guess.outcome === 'warm' ? 'warm' : 'neutral',
				text: res.guess.message
			};
			text = '';
			pending = null;
			saveDraft();
			if (res.state.status === 'solved') {
				void session.reload().catch(() => {});
			} else {
				queueMicrotask(() => input?.focus());
			}
		} catch (err) {
			if (!(err instanceof ApiError)) throw err;
			if (err.code === 'already_completed' || err.code === 'no_mystery') {
				await load(target, true);
			} else if (err.code === 'duplicate_guess') {
				feedback = { tone: 'warn', text: err.message };
				pending = null;
				shake();
			} else if (err.transient) {
				// Nothing was charged. The text and its key stay, so "try again" is safe.
				feedback = { tone: 'bad', text: err.message };
			} else {
				feedback = { tone: 'warn', text: err.message };
				pending = null;
				shake();
			}
			queueMicrotask(() => input?.focus());
		} finally {
			submitting = false;
		}
	}

	function onkeydown(e: KeyboardEvent) {
		if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) {
			e.preventDefault();
			void submit();
		}
	}

	async function giveUp() {
		if (!game || givingUp) return;
		givingUp = true;
		try {
			game = await api.post<GameState>(`/mysteries/${mutRef}/give-up`);
			fresh = [];
			feedback = null;
			text = '';
			saveDraft();
			giveUpOpen = false;
		} catch (err) {
			giveUpOpen = false;
			if (err instanceof ApiError) {
				if (err.code === 'already_completed') await load(target, true);
				else toasts.show(err.message, 'bad');
			} else throw err;
		} finally {
			givingUp = false;
		}
	}

	async function resetTutorial() {
		if (resetting) return;
		resetting = true;
		try {
			game = await api.post<GameState>('/mysteries/tutorial/reset');
			feedback = null;
			fresh = [];
			text = '';
			pending = null;
			saveDraft();
		} catch (err) {
			if (err instanceof ApiError) toasts.show(err.message, 'bad');
			else throw err;
		} finally {
			resetting = false;
		}
	}

	async function copyShare() {
		if (!game?.share) return;
		const value = game.share.text;
		try {
			await navigator.clipboard.writeText(value);
		} catch {
			// Older browsers and insecure contexts: fall back to a hidden field.
			const ta = document.createElement('textarea');
			ta.value = value;
			ta.setAttribute('readonly', '');
			ta.className = 'sr-only';
			document.body.appendChild(ta);
			ta.select();
			const ok = document.execCommand('copy');
			ta.remove();
			if (!ok) {
				toasts.show("Couldn't copy automatically. Select the text and copy it.", 'bad');
				return;
			}
		}
		copied = true;
		toasts.show('Result copied. No spoilers included.', 'good');
		setTimeout(() => (copied = false), 2500);
	}

	async function nativeShare() {
		if (!game?.share) return;
		try {
			await navigator.share({ text: game.share.text });
		} catch (err) {
			if (err instanceof DOMException && err.name === 'AbortError') return;
			await copyShare();
		}
	}

	function useSuggestion(s: string) {
		text = s;
		saveDraft();
		input?.focus();
	}

	function onRollover() {
		// Midnight passed while the page was open.
		if (target === 'today') {
			if (game && !done && game.guess_count > 0) {
				rolledOver = true;
				void load(game.number!, true);
			} else if (game && done) {
				rolledOver = true;
			} else {
				void load('today');
			}
		} else if (game) {
			void load(target, true);
		}
	}

	const squares = (n: number) => '■'.repeat(n);
</script>

{#if loading}
	<div class="card p-6 sm:p-9" aria-busy="true" aria-label="Loading the mystery">
		<div class="skeleton h-3 w-40"></div>
		<div class="skeleton mt-5 h-9 w-3/4"></div>
		<div class="skeleton mt-6 h-4 w-full"></div>
		<div class="skeleton mt-2.5 h-4 w-11/12"></div>
		<div class="skeleton mt-2.5 h-4 w-2/3"></div>
		<div class="skeleton mt-8 h-24 w-full"></div>
	</div>
{:else if loadError}
	<div class="card p-8 text-center sm:p-12">
		{#if loadError.code === 'no_mystery'}
			<p class="eyebrow">Case file missing</p>
			<h1 class="mt-3 text-3xl">
				{target === 'today' ? "Today's mystery isn't ready yet" : 'There is no mystery here'}
			</h1>
			<p class="mx-auto mt-3 max-w-md text-soft">
				{target === 'today'
					? "We're still preparing today's case. Please check back shortly — in the meantime the archive is open."
					: "This case doesn't exist, or it hasn't been released yet."}
			</p>
			<div class="mt-6 flex justify-center gap-3">
				<a class="btn btn-primary" href="/archive">Browse the archive</a>
				{#if target !== 'today'}<a class="btn" href="/">Today's mystery</a>{/if}
			</div>
		{:else}
			<p class="eyebrow">Connection trouble</p>
			<h1 class="mt-3 text-3xl">We couldn't load the mystery</h1>
			<p class="mx-auto mt-3 max-w-md text-soft">{loadError.message}</p>
			<button class="btn btn-primary mt-6" onclick={() => load(target)}>
				<Icon name="refresh" size={18} /> Try again
			</button>
		{/if}
	</div>
{:else if game}
	{#if rolledOver}
		<Notice tone="warn" class="mb-5">
			A new mystery has been released.
			{#if !done}Finishing this one now counts as archive play: it won't affect your streak or the leaderboard.{/if}
			<a class="link ml-1 font-medium" href="/" data-sveltekit-reload>Play the new mystery</a>
		</Notice>
	{/if}

	<article class="card relative overflow-hidden" data-testid="game" data-status={game.status} data-kind={game.kind}>
		<header class="border-b border-line px-5 pt-6 pb-6 sm:px-9 sm:pt-9 sm:pb-8">
			<div class="eyebrow flex flex-wrap items-center gap-x-3 gap-y-1.5">
				{#if game.kind === 'tutorial'}
					<span class="text-amber">Practice case</span>
				{:else}
					<span class="text-amber" data-testid="case-number">Case #{game.number}</span>
					<span aria-hidden="true">·</span>
					<span class="hidden sm:inline">{longDate(game.date!)}</span>
					<span class="sm:hidden">{shortDate(game.date!)}</span>
				{/if}
				<span aria-hidden="true">·</span>
				<Difficulty level={game.difficulty} />
				{#if game.kind === 'archive'}
					<span class="tag">Archive</span>
				{/if}
			</div>
			<!-- The practice case sits inside the how-to-play page, which has its own main heading. -->
			<svelte:element this={game.kind === 'tutorial' ? 'h3' : 'h1'} class="mt-4 font-serif text-[2rem] leading-[1.1] text-ink sm:text-[2.6rem]" data-testid="title">
				{game.title}
			</svelte:element>
			<p class="mt-5 font-serif text-[1.2rem] leading-[1.65] text-ink sm:text-[1.3rem]" data-testid="story">
				{game.story}
			</p>
			<p class="mt-4 font-serif text-[1.3rem] italic text-amber sm:text-[1.45rem]" data-testid="question">
				{game.question}
			</p>
		</header>

		<section class="px-5 py-6 sm:px-9 sm:py-8" aria-labelledby="solution-heading">
			<div class="flex items-end justify-between gap-4">
				<div>
					<h2 id="solution-heading" class="eyebrow">The hidden story</h2>
					<p class="mt-1 text-sm text-soft" data-testid="progress">
						<span class="num text-ink">{game.found_count}</span> of
						<span class="num text-ink">{game.fragment_count}</span> parts uncovered
					</p>
				</div>
				<div class="text-right">
					<p class="eyebrow">Guesses</p>
					<p class="num text-2xl leading-none text-ink mt-1" data-testid="guess-count">{game.guess_count}</p>
				</div>
			</div>

			<ol class="mt-5 space-y-3" data-testid="fragments">
				{#each game.fragments as f (f.position)}
					<li
						class="fragment {f.discovered ? 'is-found' : f.text != null ? 'is-shown' : 'is-hidden'}"
						data-testid="fragment"
						data-discovered={f.discovered}
						data-visible={f.text != null}
					>
						<span class="fragment-no num" aria-hidden="true">{String(f.position).padStart(2, '0')}</span>
						{#if f.text != null}
							<div class="min-w-0 flex-1 {fresh.includes(f.position) ? 'animate-reveal' : ''}">
								<p class="font-serif text-[1.125rem] leading-[1.6] text-ink">{f.text}</p>
								<p class="mt-1.5 font-mono text-[0.6875rem] tracking-wider text-mute uppercase">
									{#if f.discovered}
										<span class="text-green">Uncovered</span>{#if f.guess_seq} · guess {f.guess_seq}{/if}
									{:else}
										Revealed after giving up
									{/if}
								</p>
							</div>
						{:else}
							<!-- Every hidden part renders the same three bars: nothing about
							     the real text (not even its length) reaches the browser. -->
							<div class="min-w-0 flex-1" role="img" aria-label="Part {f.position}: not uncovered yet">
								<span class="redact w-full"></span>
								<span class="redact w-[94%]"></span>
								<span class="redact w-[58%]"></span>
							</div>
						{/if}
					</li>
				{/each}
			</ol>
		</section>

		{#if !done}
			<section class="border-t border-line bg-raised/40 px-5 py-6 sm:px-9 sm:py-7" aria-label="Make a guess">
				<form onsubmit={submit} class={nudge ? 'animate-nudge' : ''} onanimationend={() => (nudge = false)}>
					<label class="label" for="guess-input">
						What happened? Describe any part of the story, or ask a yes/no question.
					</label>
					<div class="flex flex-col gap-2.5 sm:flex-row sm:items-start">
						<div class="relative flex-1">
							<textarea
								id="guess-input"
								bind:this={input}
								bind:value={text}
								oninput={saveDraft}
								{onkeydown}
								class="field resize-none pr-14 leading-snug"
								rows="2"
								maxlength={max}
								placeholder={game.guess_count === 0 ? 'e.g. “He recognised someone in the picture” or “Was anyone else there?”' : 'Your next theory or question…'}
								autocomplete="off"
								autocapitalize="sentences"
								spellcheck="true"
								enterkeyhint="send"
								readonly={submitting}
								aria-describedby="guess-help guess-feedback"
								data-testid="guess-input"
							></textarea>
							<span
								class="num pointer-events-none absolute right-3 bottom-2 text-[0.6875rem] {[...text].length > max - 20 ? 'text-amber' : 'text-mute'}"
								aria-hidden="true">{[...text].length}/{max}</span
							>
						</div>
						<button class="btn btn-primary sm:min-h-[62px] sm:min-w-[7.5rem]" type="submit" disabled={submitting} data-testid="guess-submit">
							{#if submitting}
								<span class="spinner"></span> Judging…
							{:else}
								Guess
							{/if}
						</button>
					</div>
					<p id="guess-help" class="mt-2 text-[0.8125rem] text-mute">
						Every accepted guess or question costs one point. Press Enter to submit{game.kind === 'tutorial' ? ' — this practice case never counts.' : '.'}
					</p>
				</form>

				{#if suggestions.length && game.guess_count < suggestions.length + 2}
					<div class="mt-4">
						<p class="eyebrow mb-2">Stuck? Try one of these</p>
						<div class="flex flex-wrap gap-2">
							{#each suggestions as s (s)}
								<button type="button" class="btn btn-sm h-auto text-left font-normal whitespace-normal" onclick={() => useSuggestion(s)}>
									“{s}”
								</button>
							{/each}
						</div>
					</div>
				{/if}

				<div id="guess-feedback" class="mt-3 {game.guess_count > 0 || submitting || feedback ? 'min-h-[3.25rem]' : ''}" aria-live="polite" aria-atomic="true" data-testid="feedback">
					{#if submitting}
						<p class="flex items-center gap-2.5 text-soft"><span class="spinner text-amber"></span> The referee is reading your guess…</p>
					{:else if feedback}
						{#key feedback}
							<div
								class="animate-pop flex items-start gap-3 rounded-xl border px-4 py-3
								{feedback.tone === 'good'
									? 'border-green/60 bg-green-soft'
									: feedback.tone === 'bad'
										? 'border-red/60 bg-red-soft'
										: feedback.tone === 'warn' || feedback.tone === 'warm'
											? 'border-amber/60 bg-amber-soft'
											: 'border-line-strong bg-surface'}"
								data-tone={feedback.tone}
							>
								<span class="mt-0.5 shrink-0 {feedback.tone === 'good' ? 'text-green' : feedback.tone === 'bad' ? 'text-red' : feedback.tone === 'warn' || feedback.tone === 'warm' ? 'text-amber' : 'text-mute'}">
									<Icon name={feedback.tone === 'good' ? 'check' : feedback.tone === 'warm' ? 'flame' : feedback.tone === 'neutral' ? 'info' : 'alert'} size={18} />
								</span>
								<div class="min-w-0 flex-1">
									<p class="font-medium text-ink">{feedback.text}</p>
									{#if feedback.tone === 'bad'}
										<button class="link mt-1 text-sm" type="button" onclick={() => submit()}>Try again</button>
									{/if}
								</div>
							</div>
						{/key}
					{/if}
				</div>
			</section>
		{:else}
			<section class="border-t border-line bg-raised/40 px-5 py-7 sm:px-9 sm:py-9" aria-label="Result" data-testid="result">
				<div class="animate-pop">
					{#if game.status === 'solved'}
						<p class="eyebrow text-green">Case closed</p>
						<h2 class="mt-2 text-3xl sm:text-4xl" data-testid="result-title">
							Solved in {plural(game.guess_count, 'guess', 'guesses')}
						</h2>
					{:else}
						<p class="eyebrow">Case surrendered</p>
						<h2 class="mt-2 text-3xl sm:text-4xl" data-testid="result-title">You gave up</h2>
					{/if}

					<p class="mt-2 text-soft" data-testid="result-note">
						{#if game.kind === 'tutorial'}
							That's how it works. The practice case never counts towards your statistics.
						{:else if game.status === 'gave_up'}
							The full story is revealed above. No score is recorded for this case{game.kind === 'daily' ? ', and your streak has been reset' : ''}.
						{:else if game.official}
							Official result — it counts for your streak and today's leaderboard.
						{:else}
							Archive play — it's recorded in your history, but doesn't affect your streak or any leaderboard.
						{/if}
					</p>

					{#if game.kind !== 'tutorial' && (game.streak || game.rank)}
						<dl class="mt-5 flex flex-wrap gap-3">
							{#if game.streak && game.official}
								<div class="stat">
									<dt class="eyebrow flex items-center gap-1.5"><Icon name="flame" size={14} /> Streak</dt>
									<dd class="num mt-1 text-2xl text-ink" data-testid="streak">{game.streak.current}</dd>
								</div>
								<div class="stat">
									<dt class="eyebrow">Longest</dt>
									<dd class="num mt-1 text-2xl text-ink">{game.streak.longest}</dd>
								</div>
							{/if}
							{#if game.rank}
								<a class="stat hover:border-amber" href="/leaderboard">
									<dt class="eyebrow flex items-center gap-1.5"><Icon name="trophy" size={14} /> Today's rank</dt>
									<dd class="num mt-1 text-2xl text-ink" data-testid="rank">
										#{game.rank.rank}<span class="text-base text-mute"> of {game.rank.total}</span>
									</dd>
								</a>
							{/if}
						</dl>
					{/if}

					{#if game.share}
						<div class="mt-6 rounded-xl border border-line-strong bg-surface p-4">
							<p class="eyebrow">Share without spoilers</p>
							<pre class="mt-2 font-mono text-sm leading-relaxed whitespace-pre-wrap text-ink" data-testid="share-text">{game.share.text}</pre>
							<div class="mt-3 flex flex-wrap gap-2.5">
								<button class="btn btn-primary btn-sm" onclick={copyShare} data-testid="share-copy">
									<Icon name={copied ? 'check' : 'copy'} size={16} />
									{copied ? 'Copied' : 'Copy result'}
								</button>
								{#if canShare}
									<button class="btn btn-sm" onclick={nativeShare} data-testid="share-native">
										<Icon name="share" size={16} /> Share…
									</button>
								{/if}
							</div>
						</div>
					{/if}

					{#if game.kind === 'tutorial'}
						<div class="mt-6 flex flex-wrap gap-2.5">
							<a class="btn btn-primary" href="/">Play today's mystery</a>
							<button class="btn" onclick={resetTutorial} disabled={resetting}>
								<Icon name="refresh" size={16} /> Practise again
							</button>
						</div>
					{:else}
						{#if game.kind === 'daily' && game.status === 'solved' && session.me?.guest}
							<Notice class="mt-5">
								You're playing as a guest.
								{#if session.config?.registration_enabled}
									<a class="link font-medium" href="/register">Create a free account</a> to keep your streak and statistics on every device{session.config?.guest_leaderboard_enabled && !session.me?.guest_alias ? ', or ' : '.'}
								{/if}
								{#if session.config?.guest_leaderboard_enabled && !session.me?.guest_alias}
									<a class="link font-medium" href="/leaderboard">add a name</a> to appear on today's leaderboard.
								{/if}
							</Notice>
						{/if}
						<div class="mt-6 flex flex-wrap items-center justify-between gap-4 border-t border-line pt-5">
							<p class="text-soft">
								Next mystery in
								<span class="text-lg text-ink"><Countdown to={game.next_mystery_at} onelapsed={onRollover} /></span>
							</p>
							<div class="flex flex-wrap gap-2.5">
								{#if game.kind === 'archive'}
									<a class="btn btn-sm" href="/">Today's mystery</a>
								{/if}
								<a class="btn btn-sm" href="/archive">Play the archive</a>
							</div>
						</div>
					{/if}
				</div>
			</section>
		{/if}

		{#if game.guesses.length}
			<section class="border-t border-line px-5 py-6 sm:px-9 sm:py-7" aria-labelledby="log-heading">
				<h2 id="log-heading" class="eyebrow">Your guesses</h2>
				<ol class="mt-3 divide-y divide-line" reversed data-testid="guesses">
					{#each [...game.guesses].reverse() as g (g.seq)}
						<li class="flex items-start gap-3 py-2.5" data-testid="guess" data-outcome={g.outcome}>
							<span class="num mt-0.5 w-6 shrink-0 text-right text-sm text-mute">{g.seq}</span>
							<span class="min-w-0 flex-1 break-words text-ink">{g.text}</span>
							<span class="flex shrink-0 items-center justify-end gap-2 text-right">
								{#if g.answer}
									<span class="tag" aria-hidden="true" data-testid="answer" data-answer={g.answer}>{answerLabel[g.answer]}</span>
								{/if}
								{#if g.outcome === 'discovered'}
									<span class="font-mono text-sm tracking-[0.15em] text-green" aria-hidden="true">{squares(g.revealed)}</span>
									<span class="sr-only">{g.message}</span>
								{:else if g.outcome === 'warm'}
									<span class="tag tag-amber" aria-hidden="true"><Icon name="flame" size={12} />Warm</span>
									<span class="sr-only">{g.message}</span>
								{:else if g.outcome === 'already'}
									<span class="font-mono text-xs tracking-wider text-mute uppercase">Known</span>
									<span class="sr-only">{g.message}</span>
								{:else}
									<span class="font-mono text-sm text-mute" aria-hidden="true">—</span>
									<span class="sr-only">{g.message}</span>
								{/if}
							</span>
						</li>
					{/each}
				</ol>
			</section>
		{/if}

		{#if !done}
			<footer class="flex flex-wrap items-center justify-between gap-3 border-t border-line px-5 py-4 sm:px-9">
				<p class="text-[0.8125rem] text-mute">
					{#if game.kind === 'daily'}
						{#if game.counts_for_day}
							Solve it before midnight to count for your streak. New mystery in
							<Countdown to={game.next_mystery_at} onelapsed={onRollover} />.
						{/if}
					{:else if game.kind === 'archive'}
						Archive play never affects your streak or the leaderboard.
					{:else}
						Practice case — play it as often as you like.
					{/if}
				</p>
				<div class="flex gap-2">
					{#if game.kind === 'tutorial' && game.guess_count > 0}
						<button class="btn btn-ghost btn-sm" onclick={resetTutorial} disabled={resetting}>
							<Icon name="refresh" size={16} /> Start over
						</button>
					{/if}
					<button class="btn btn-ghost btn-sm" onclick={() => (giveUpOpen = true)} data-testid="give-up">
						<Icon name="flag" size={16} /> Give up
					</button>
				</div>
			</footer>
		{/if}
	</article>

	{#if game.kind === 'archive' && (game.prev_number || game.next_number)}
		<nav class="mt-5 flex items-center justify-between gap-3" aria-label="Neighbouring mysteries">
			{#if game.prev_number}
				<a class="btn btn-sm" href="/archive/{game.prev_number}"><Icon name="arrow-left" size={16} /> #{game.prev_number}</a>
			{:else}<span></span>{/if}
			{#if game.next_number}
				<a class="btn btn-sm" href="/archive/{game.next_number}">#{game.next_number} <Icon name="arrow-right" size={16} /></a>
			{/if}
		</nav>
	{/if}

	<Dialog open={giveUpOpen} title="Give up on this mystery?" onclose={() => (giveUpOpen = false)}>
		<p>The full story will be revealed, and this can't be undone.</p>
		{#if game.kind === 'daily'}
			<ul class="mt-3 list-disc space-y-1 pl-5">
				<li>You won't get a score for today.</li>
				<li>You won't appear on today's leaderboard.</li>
				<li>Your current streak will end.</li>
			</ul>
		{:else if game.kind === 'archive'}
			<p class="mt-2">Archive cases never affect your streak, so only your pride is at stake.</p>
		{:else}
			<p class="mt-2">It's only practice — nothing is recorded.</p>
		{/if}
		{#snippet actions()}
			<button class="btn" onclick={() => (giveUpOpen = false)} data-testid="give-up-cancel">Keep investigating</button>
			<button class="btn btn-danger" onclick={giveUp} disabled={givingUp} data-testid="give-up-confirm">
				{#if givingUp}<span class="spinner"></span>{/if}
				Reveal the story
			</button>
		{/snippet}
	</Dialog>
{/if}

<style>
	.fragment {
		display: flex;
		gap: 0.9rem;
		padding: 0.95rem 1rem;
		border-radius: 12px;
		border: 1px solid var(--line);
		background: var(--bg);
		/* Hidden and revealed parts share a minimum height, so uncovering one
		   never makes the page jump. */
		min-height: 5.4rem;
		transition:
			border-color 0.4s,
			background-color 0.4s;
	}
	.fragment.is-found {
		border-color: color-mix(in srgb, var(--green) 45%, var(--line));
		background: linear-gradient(90deg, var(--green-soft), transparent 55%), var(--bg);
	}
	.fragment.is-shown {
		border-style: dashed;
		border-color: var(--line-strong);
	}
	.fragment-no {
		flex: none;
		width: 1.6rem;
		padding-top: 0.2rem;
		font-size: 0.75rem;
		color: var(--ink-mute);
	}
	.fragment.is-found .fragment-no {
		color: var(--green);
	}
	.redact {
		display: block;
		height: 1.05rem;
		margin-top: 0.42rem;
		border-radius: 3px;
		background:
			repeating-linear-gradient(105deg, transparent 0 14px, rgba(255, 255, 255, 0.025) 14px 15px), var(--redact);
		box-shadow: 0 0 0 1px var(--redact-edge) inset;
	}
	.redact:first-child {
		margin-top: 0.25rem;
	}
	@media (min-width: 640px) {
		.fragment {
			min-height: 6.25rem;
		}
	}
	@media (max-width: 639px) {
		.fragment {
			padding: 0.75rem 0.85rem;
			gap: 0.6rem;
		}
		.redact {
			height: 0.85rem;
			margin-top: 0.36rem;
		}
	}
	.stat {
		display: block;
		min-width: 7rem;
		padding: 0.7rem 0.95rem;
		border-radius: 12px;
		border: 1px solid var(--line-strong);
		background: var(--surface);
		text-decoration: none;
		transition: border-color 0.15s;
	}
</style>
