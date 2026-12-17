<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { api, ApiError, query } from '#lib/api.ts';
	import Difficulty from '#lib/components/Difficulty.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import Pager from '#lib/components/Pager.svelte';
	import { plural, shortDate } from '#lib/format.ts';
	import type { ArchiveEntry, Paged } from '#lib/types.ts';

	let data = $state<Paged<ArchiveEntry> | null>(null);
	let loading = $state(true);
	let error = $state('');
	let search = $state(page.url.searchParams.get('q') ?? '');

	const params = $derived({
		page: Number(page.url.searchParams.get('page') ?? 1) || 1,
		status: page.url.searchParams.get('status') ?? '',
		difficulty: page.url.searchParams.get('difficulty') ?? '',
		sort: page.url.searchParams.get('sort') ?? '',
		q: page.url.searchParams.get('q') ?? ''
	});

	$effect(() => {
		const p = params;
		const ctrl = new AbortController();
		loading = true;
		error = '';
		api
			.get<Paged<ArchiveEntry>>('/archive' + query(p), ctrl.signal)
			.then((d) => {
				data = d;
				loading = false;
			})
			.catch((err) => {
				if (ctrl.signal.aborted) return;
				error = err instanceof ApiError ? err.message : 'Could not load the archive.';
				loading = false;
			});
		return () => ctrl.abort();
	});

	function update(patch: Record<string, string | number>) {
		const next = { ...params, page: 1, ...patch };
		void goto('/archive' + query({ ...next, page: next.page > 1 ? next.page : undefined }), { reset: 'page' in patch });
	}

	const filtered = $derived(!!(params.status || params.difficulty || params.q));

	const statusLabel: Record<string, string> = {
		not_started: 'Unplayed',
		in_progress: 'In progress',
		solved: 'Solved',
		gave_up: 'Gave up'
	};
</script>

<svelte:head>
	<title>Archive — WhatTheClue</title>
</svelte:head>

<div class="mx-auto max-w-4xl">
	<p class="eyebrow">Cold cases</p>
	<h1 class="mt-2 text-4xl">The archive</h1>
	<p class="mt-3 max-w-2xl text-soft">
		Every past mystery, playable any time. Archive results are saved to your history, but only a mystery solved on its own day counts for your streak and the leaderboard.
	</p>

	<form
		class="mt-7 grid gap-3 sm:grid-cols-[1fr_auto_auto_auto]"
		onsubmit={(e) => {
			e.preventDefault();
			update({ q: search.trim() });
		}}
		role="search"
		aria-label="Filter the archive"
	>
		<div class="relative">
			<span class="pointer-events-none absolute top-1/2 left-3 -translate-y-1/2 text-mute"><Icon name="search" size={18} /></span>
			<label class="sr-only" for="archive-q">Search titles</label>
			<input id="archive-q" class="field pl-10" type="search" maxlength="60" placeholder="Search titles" bind:value={search} />
		</div>
		<div>
			<label class="sr-only" for="archive-status">Status</label>
			<select id="archive-status" class="field" value={params.status} onchange={(e) => update({ status: e.currentTarget.value })}>
				<option value="">Any status</option>
				<option value="unplayed">Unplayed</option>
				<option value="in_progress">In progress</option>
				<option value="solved">Solved</option>
				<option value="gave_up">Gave up</option>
			</select>
		</div>
		<div>
			<label class="sr-only" for="archive-difficulty">Difficulty</label>
			<select id="archive-difficulty" class="field" value={params.difficulty} onchange={(e) => update({ difficulty: e.currentTarget.value })}>
				<option value="">Any difficulty</option>
				<option value="1">1 · Gentle</option>
				<option value="2">2 · Easy</option>
				<option value="3">3 · Moderate</option>
				<option value="4">4 · Hard</option>
				<option value="5">5 · Fiendish</option>
			</select>
		</div>
		<div>
			<label class="sr-only" for="archive-sort">Order</label>
			<select id="archive-sort" class="field" value={params.sort} onchange={(e) => update({ sort: e.currentTarget.value })}>
				<option value="">Newest first</option>
				<option value="oldest">Oldest first</option>
			</select>
		</div>
	</form>

	<div class="mt-6" aria-live="polite" aria-busy={loading}>
		{#if error}
			<Notice tone="bad">{error}</Notice>
		{:else if !data}
			<div class="grid gap-3 sm:grid-cols-2">
				{#each [1, 2, 3, 4, 5, 6] as i (i)}<div class="skeleton h-[6.5rem]"></div>{/each}
			</div>
		{:else if data.items.length === 0}
			<div class="card p-8 text-center">
				<h2 class="text-xl">{filtered ? 'No mysteries match those filters' : 'The archive is empty'}</h2>
				<p class="mt-2 text-soft">
					{filtered ? 'Try a different search or clear the filters.' : 'Past mysteries will appear here after their day has ended.'}
				</p>
				{#if filtered}
					<a class="btn mt-5" href="/archive" onclick={() => (search = '')}>Clear filters</a>
				{/if}
			</div>
		{:else}
			<p class="mb-3 text-sm text-mute" data-testid="archive-total">{plural(data.total, 'mystery', 'mysteries')}</p>
			<ul class="grid gap-3 sm:grid-cols-2 {loading ? 'opacity-60' : ''}" data-testid="archive-list">
				{#each data.items as m (m.number)}
					<li>
						<a
							class="card group flex h-full items-start gap-4 p-4 no-underline transition-colors hover:border-amber sm:p-5"
							href={m.is_today ? '/' : `/archive/${m.number}`}
							data-testid="archive-item"
							data-status={m.status}
						>
							<span class="num w-9 shrink-0 pt-1 text-sm text-mute">#{m.number}</span>
							<span class="min-w-0 flex-1">
								<span class="block font-serif text-xl leading-snug text-ink group-hover:text-amber">{m.title}</span>
								<span class="mt-1.5 flex flex-wrap items-center gap-x-3 gap-y-1 text-sm text-mute">
									<span>{shortDate(m.date)}</span>
									<Difficulty level={m.difficulty} />
									{#if m.is_today}<span class="tag tag-amber">Today</span>{/if}
								</span>
							</span>
							<span class="shrink-0 text-right">
								{#if m.status === 'solved'}
									<span class="tag tag-green"><Icon name="check" size={12} /> {m.score}</span>
									{#if m.official}<span class="mt-1 block font-mono text-[0.625rem] tracking-wider text-mute uppercase">Official</span>{/if}
								{:else if m.status === 'gave_up'}
									<span class="tag">{statusLabel.gave_up}</span>
								{:else if m.status === 'in_progress'}
									<span class="tag tag-amber">{statusLabel.in_progress}</span>
								{:else}
									<span class="text-mute group-hover:text-amber"><Icon name="arrow-right" size={18} /></span>
								{/if}
							</span>
						</a>
					</li>
				{/each}
			</ul>
			<Pager page={data.page} pages={data.pages} onpage={(p) => update({ page: p })} label="Archive pages" prev="Previous" next="Next" />
		{/if}
	</div>
</div>
