<script lang="ts">
	import { onMount } from 'svelte';
	import { api, ApiError } from '#lib/api.ts';
	import Icon from '#lib/components/Icon.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import { percent, shortDate } from '#lib/format.ts';
	import { session } from '#lib/session.svelte.ts';
	import type { Stats } from '#lib/types.ts';

	let stats = $state<Stats | null>(null);
	let error = $state('');

	onMount(async () => {
		try {
			stats = await api.get<Stats>('/stats');
		} catch (err) {
			error = err instanceof ApiError ? err.message : 'Could not load your statistics.';
		}
	});

	const peak = $derived(Math.max(1, ...(stats?.distribution.map((b) => b.count) ?? [1])));
</script>

<svelte:head>
	<title>Statistics — WhatTheClue</title>
</svelte:head>

<div class="mx-auto max-w-3xl">
	<p class="eyebrow">Your record</p>
	<h1 class="mt-2 text-4xl">Statistics</h1>

	{#if error}
		<Notice tone="bad" class="mt-6">{error}</Notice>
	{:else if !stats}
		<div class="mt-6 grid grid-cols-2 gap-3 sm:grid-cols-4">
			{#each [1, 2, 3, 4] as i (i)}<div class="skeleton h-24"></div>{/each}
		</div>
		<div class="skeleton mt-4 h-56"></div>
	{:else}
		{#if session.me?.guest}
			<Notice class="mt-5">
				These statistics are stored for this browser only.
				{#if session.config?.registration_enabled}
					<a class="link font-medium" href="/register">Create an account</a> to keep them on every device — your progress so far comes with you.
				{/if}
			</Notice>
		{/if}

		{#if stats.streak.at_risk}
			<Notice tone="warn" class="mt-4">
				Your {stats.streak.current}-day streak is on the line. <a class="link font-medium" href="/">Solve today's mystery</a> before midnight to keep it.
			</Notice>
		{/if}

		<dl class="mt-6 grid grid-cols-2 gap-3 sm:grid-cols-4" data-testid="stats">
			<div class="card p-4">
				<dt class="eyebrow flex items-center gap-1.5"><Icon name="flame" size={14} /> Streak</dt>
				<dd class="num mt-2 text-4xl text-amber" data-testid="stat-streak">{stats.streak.current}</dd>
				<dd class="mt-1 text-xs text-mute">Longest {stats.streak.longest}</dd>
			</div>
			<div class="card p-4">
				<dt class="eyebrow">Solved</dt>
				<dd class="num mt-2 text-4xl text-ink" data-testid="stat-solved">{stats.solved}</dd>
				<dd class="mt-1 text-xs text-mute">{stats.official_solved} on the day</dd>
			</div>
			<div class="card p-4">
				<dt class="eyebrow">Solve rate</dt>
				<dd class="num mt-2 text-4xl text-ink">{stats.played ? percent(stats.solve_rate) : '—'}</dd>
				<dd class="mt-1 text-xs text-mute">{stats.played} played · {stats.gave_up} given up</dd>
			</div>
			<div class="card p-4">
				<dt class="eyebrow">Average</dt>
				<dd class="num mt-2 text-4xl text-ink">{stats.average_score !== null ? stats.average_score.toFixed(1) : '—'}</dd>
				<dd class="mt-1 text-xs text-mute">Best {stats.best_score ?? '—'} · guesses per solve</dd>
			</div>
		</dl>

		<section class="card mt-4 p-5 sm:p-6" aria-labelledby="dist-heading">
			<h2 id="dist-heading" class="text-xl">Guesses per solved mystery</h2>
			{#if stats.solved === 0}
				<p class="mt-3 text-soft">Solve a mystery to start filling this in.</p>
			{:else}
				<ol class="mt-4 space-y-1.5">
					{#each stats.distribution as b (b.label)}
						<li class="flex items-center gap-3">
							<span class="num w-7 shrink-0 text-right text-sm text-mute">{b.label}</span>
							<span class="h-6 flex-1 overflow-hidden rounded bg-raised">
								<span class="bar block h-full rounded {b.count ? 'bg-amber' : ''}" style:width="{(b.count / peak) * 100}%"></span>
							</span>
							<span class="num w-7 shrink-0 text-sm text-ink">{b.count}</span>
							<span class="sr-only">{b.count} solved in {b.label} guesses</span>
						</li>
					{/each}
				</ol>
			{/if}
		</section>

		<section class="mt-8" aria-labelledby="history-heading">
			<h2 id="history-heading" class="text-xl">Recent cases</h2>
			{#if stats.history.length === 0}
				<div class="card mt-3 p-8 text-center">
					<p class="text-soft">You haven't played a mystery yet.</p>
					<a class="btn btn-primary mt-4" href="/">Play today's mystery</a>
				</div>
			{:else}
				<div class="card mt-3 overflow-hidden">
					<table class="table-wtc">
						<thead>
							<tr>
								<th scope="col">#</th>
								<th scope="col">Mystery</th>
								<th scope="col" class="hidden sm:table-cell">Date</th>
								<th scope="col" class="text-right">Result</th>
							</tr>
						</thead>
						<tbody>
							{#each stats.history as h (h.number)}
								<tr>
									<td class="num text-mute">{h.number}</td>
									<td class="max-w-0 w-full"><a class="block truncate text-ink hover:text-amber" href="/archive/{h.number}">{h.title}</a></td>
									<td class="hidden whitespace-nowrap text-mute sm:table-cell">{shortDate(h.date)}</td>
									<td class="text-right whitespace-nowrap">
										{#if h.status === 'solved'}
											<span class="tag {h.official ? 'tag-green' : ''}">{h.score} {h.official ? '· official' : '· archive'}</span>
										{:else if h.status === 'gave_up'}
											<span class="tag">Gave up</span>
										{:else}
											<span class="tag tag-amber">In progress</span>
										{/if}
									</td>
								</tr>
							{/each}
						</tbody>
					</table>
				</div>
			{/if}
		</section>
	{/if}
</div>

<style>
	.bar {
		min-width: 0;
		transition: width 0.5s cubic-bezier(0.2, 0.7, 0.2, 1);
	}
</style>
