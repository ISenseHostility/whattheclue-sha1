<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { api, ApiError, query } from '#lib/api.ts';
	import Icon from '#lib/components/Icon.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import Pager from '#lib/components/Pager.svelte';
	import { clockTime, longDate, plural } from '#lib/format.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import type { Leaderboard } from '#lib/types.ts';

	let board = $state<Leaderboard | null>(null);
	let loading = $state(true);
	let error = $state('');
	let alias = $state('');
	let aliasError = $state('');
	let saving = $state(false);
	let version = $state(0);

	const params = $derived({
		date: page.url.searchParams.get('date') ?? '',
		page: Number(page.url.searchParams.get('page') ?? 1) || 1
	});

	$effect(() => {
		const p = params;
		void version;
		const ctrl = new AbortController();
		loading = true;
		error = '';
		api
			.get<Leaderboard>('/leaderboard' + query({ date: p.date, page: p.page > 1 ? p.page : undefined }), ctrl.signal)
			.then((b) => {
				board = b;
				alias = b.guest_alias ?? '';
				loading = false;
			})
			.catch((err) => {
				if (ctrl.signal.aborted) return;
				error = err instanceof ApiError ? err.message : 'Could not load the leaderboard.';
				if (err instanceof ApiError && err.code === 'no_mystery') board = null;
				loading = false;
			});
		return () => ctrl.abort();
	});

	function go(date: string | undefined, p = 1) {
		void goto('/leaderboard' + query({ date, page: p > 1 ? p : undefined }), { reset: false });
	}

	async function saveAlias(e: Event) {
		e.preventDefault();
		if (saving) return;
		saving = true;
		aliasError = '';
		try {
			const res = await api.put<{ guest_alias: string }>('/leaderboard/alias', { alias });
			toasts.show(res.guest_alias ? `You're on the board as ${res.guest_alias}.` : 'Removed from the leaderboard.', 'good');
			await session.reload();
			version++;
		} catch (err) {
			aliasError = err instanceof ApiError ? err.message : 'Could not save that name.';
		} finally {
			saving = false;
		}
	}

	const hints: Record<string, string> = {
		not_played: "You haven't played this mystery yet. Solve it today to join the board.",
		in_progress: "You're still investigating. Finish today's mystery to join the board.",
		gave_up: 'You gave up on this mystery, so no score was recorded.',
		not_official: 'You solved this one from the archive. Only same-day results appear on a leaderboard.',
		verify_email: 'Verify your email address to appear on leaderboards.',
		guests_disabled: 'Leaderboards are for registered players. Create an account to appear here.'
	};
</script>

<svelte:head>
	<title>Leaderboard — WhatTheClue</title>
</svelte:head>

<div class="mx-auto max-w-3xl">
	<p class="eyebrow">Fewest guesses wins</p>
	<h1 class="mt-2 text-4xl">Leaderboard</h1>

	{#if error && !board}
		<Notice tone="bad" class="mt-6">{error}</Notice>
		<a class="btn mt-4" href="/leaderboard">Today's leaderboard</a>
	{:else if !board}
		<div class="skeleton mt-6 h-12 w-full"></div>
		<div class="skeleton mt-3 h-64 w-full"></div>
	{:else}
		<div class="mt-5 flex flex-wrap items-center justify-between gap-3">
			<div>
				<p class="font-serif text-xl text-ink" data-testid="board-date">
					#{board.number} · {longDate(board.date)}
				</p>
				<p class="mt-0.5 text-sm text-mute">
					{#if board.final}
						<span class="inline-flex items-center gap-1.5"><Icon name="lock" size={14} /> Final standings</span>
					{:else}
						Live — closes at midnight ({session.config?.timezone})
					{/if}
					· {plural(board.total, 'detective')}
				</p>
			</div>
			<div class="flex gap-2">
				<button class="btn btn-sm" disabled={!board.prev_date} onclick={() => go(board?.prev_date)} aria-label="Previous day">
					<Icon name="arrow-left" size={16} />
				</button>
				<button class="btn btn-sm" disabled={!board.next_date} onclick={() => go(board?.next_date)} aria-label="Next day">
					<Icon name="arrow-right" size={16} />
				</button>
				{#if !board.is_today}
					<a class="btn btn-sm" href="/leaderboard">Today</a>
				{/if}
			</div>
		</div>

		{#if board.me}
			<Notice tone="good" class="mt-5">
				You're <strong class="num">#{board.me.rank}</strong> with
				<strong><span class="num">{board.me.score}</span> {board.me.score === 1 ? 'guess' : 'guesses'}</strong>, listed as <strong>{board.me.name}</strong>.
			</Notice>
		{:else if board.hint === 'guest_no_alias' && board.is_today}
			<div class="card mt-5 p-5">
				<h2 class="text-lg">Put your result on the board</h2>
				<p class="mt-1 text-sm text-soft">
					You solved today's mystery as a guest. Choose a display name to appear on today's leaderboard — it's optional, and you can remove it again.
				</p>
				<form class="mt-3 flex flex-col gap-2.5 sm:flex-row" onsubmit={saveAlias}>
					<label class="sr-only" for="alias">Display name</label>
					<input id="alias" class="field" bind:value={alias} maxlength="20" minlength="3" placeholder="Display name" autocomplete="nickname" aria-invalid={!!aliasError} aria-describedby="alias-help" data-testid="alias-input" />
					<button class="btn btn-primary" disabled={saving} data-testid="alias-save">Join the board</button>
				</form>
				<p id="alias-help" class="mt-2 text-[0.8125rem] {aliasError ? 'text-red' : 'text-mute'}">
					{aliasError || '3–20 characters. Shown publicly with a “guest” label.'}
				</p>
			</div>
		{:else if hints[board.hint] && (board.is_today || board.hint === 'not_official' || board.hint === 'gave_up')}
			<Notice class="mt-5">
				{hints[board.hint]}
				{#if board.hint === 'not_played' || board.hint === 'in_progress'}
					<a class="link font-medium" href="/">Play today's mystery</a>
				{:else if board.hint === 'guests_disabled' && session.config?.registration_enabled}
					<a class="link font-medium" href="/register">Create an account</a>
				{:else if board.hint === 'verify_email'}
					<a class="link font-medium" href="/account">Open your account</a>
				{/if}
			</Notice>
		{/if}

		{#if board.me && board.me.guest && board.is_today}
			<form class="mt-3 flex flex-wrap items-center gap-2 text-sm text-mute" onsubmit={saveAlias}>
				<label for="alias2">Display name</label>
				<input id="alias2" class="field !min-h-9 max-w-[12rem] !py-1" bind:value={alias} maxlength="20" />
				<button class="btn btn-sm" disabled={saving}>Update</button>
				{#if aliasError}<span class="text-red">{aliasError}</span>{/if}
				<span>Clear the name to leave the board.</span>
			</form>
		{/if}

		<div class="card mt-5 overflow-hidden {loading ? 'opacity-60' : ''}" aria-busy={loading}>
			{#if board.rows.length === 0}
				<div class="p-8 text-center">
					<h2 class="text-xl">{board.is_today ? 'No one has cracked it yet' : 'Nobody solved this one on the day'}</h2>
					<p class="mt-2 text-soft">{board.is_today ? 'Be the first on the board.' : 'The case went unsolved.'}</p>
					{#if board.is_today}<a class="btn btn-primary mt-5" href="/">Play today's mystery</a>{/if}
				</div>
			{:else}
				<table class="table-wtc" data-testid="leaderboard">
					<caption class="sr-only">Leaderboard for mystery {board.number}</caption>
					<thead>
						<tr>
							<th scope="col" class="w-14">Rank</th>
							<th scope="col">Detective</th>
							<th scope="col" class="text-right">Guesses</th>
							<th scope="col" class="hidden text-right sm:table-cell">Solved at</th>
						</tr>
					</thead>
					<tbody>
						{#each board.rows as r, i (i)}
							<tr class={r.me ? 'bg-amber-soft' : ''} data-testid="board-row" data-me={r.me}>
								<td class="num {r.rank <= 3 ? 'text-amber' : 'text-mute'}">{r.rank}</td>
								<td class="max-w-0 w-full">
									<span class="flex items-center gap-2">
										<span class="truncate font-medium text-ink">{r.name}</span>
										{#if r.guest}<span class="tag">Guest</span>{/if}
										{#if r.me}<span class="tag tag-amber">You</span>{/if}
									</span>
								</td>
								<td class="num text-right text-ink">{r.score}</td>
								<td class="num hidden text-right text-mute sm:table-cell">{clockTime(r.completed_at)}</td>
							</tr>
						{/each}
					</tbody>
				</table>
			{/if}
		</div>
		<Pager page={board.page} pages={board.pages} onpage={(p) => go(params.date || undefined, p)} label="Leaderboard pages" />

		<p class="mt-5 text-sm text-mute">
			Players with the same number of guesses share a rank. Only mysteries solved on their own day count.
			{board.guests_listed ? 'Guests appear only if they choose a display name.' : 'Only registered players are listed.'}
		</p>
	{/if}
</div>
