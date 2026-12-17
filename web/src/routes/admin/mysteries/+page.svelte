<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import GenerateDialog from '#lib/admin/GenerateDialog.svelte';
	import Loader from '#lib/admin/Loader.svelte';
	import { CATEGORIES, type MysteryListItem } from '#lib/admin/types.ts';
	import { query } from '#lib/api.ts';
	import Pager from '#lib/components/Pager.svelte';
	import { shortDate, usd } from '#lib/format.ts';
	import type { Paged } from '#lib/types.ts';

	let generating = $state(false);
	let version = $state(0);

	const status = $derived(page.url.searchParams.get('status') ?? '');
	const pageNo = $derived(Number(page.url.searchParams.get('page') ?? 1) || 1);
	const path = $derived('/admin/mysteries' + query({ status, page: pageNo }));

	const filters = [
		['', 'All'],
		['pending_review', 'Needs review'],
		['unscheduled', 'Approved, unscheduled'],
		['scheduled', 'Scheduled'],
		['published', 'Published'],
		['rejected', 'Rejected']
	];

	function nav(patch: { status?: string; page?: number }) {
		const s = patch.status ?? status;
		const p = patch.page ?? 1;
		void goto('/admin/mysteries' + query({ status: s, page: p > 1 ? p : undefined }), { reset: false });
	}
</script>

<svelte:head><title>Mysteries — Admin — WhatTheClue</title></svelte:head>

<div class="flex flex-wrap items-center justify-between gap-3">
	<h1 class="text-3xl">Mysteries</h1>
	<div class="flex gap-2.5">
		<a class="btn btn-sm" href="/admin/mysteries/new">Write manually</a>
		<button class="btn btn-primary btn-sm" onclick={() => (generating = true)} data-testid="generate-open">Generate</button>
	</div>
</div>

<div class="mt-4 flex flex-wrap gap-1.5" role="group" aria-label="Filter by status">
	{#each filters as [value, label] (value)}
		<button class="btn btn-sm {status === value ? 'border-amber text-amber' : ''}" aria-pressed={status === value} onclick={() => nav({ status: value })}>{label}</button>
	{/each}
</div>

<div class="mt-5">
	<Loader {path} {version} poll={12000}>
		{#snippet children(data: Paged<MysteryListItem>)}
			{#if data.items.length === 0}
				<div class="card p-8 text-center text-soft">No mysteries in this view.</div>
			{:else}
				<div class="card overflow-x-auto">
					<table class="table-wtc" data-testid="admin-mysteries">
						<thead>
							<tr><th>Title</th><th>Status</th><th>Category</th><th>Diff.</th><th>Date</th><th>Quality</th><th class="text-right">Cost</th></tr>
						</thead>
						<tbody>
							{#each data.items as m (m.id)}
								<tr data-status={m.status}>
									<td class="min-w-[14rem]">
										<a class="font-medium text-ink hover:text-amber" href="/admin/mysteries/{m.id}">{m.title}</a>
										<span class="block text-xs text-mute">{m.source}{m.kind === 'tutorial' ? ' · tutorial' : ''}</span>
									</td>
									<td>
										{#if m.status === 'pending_review'}<span class="tag tag-amber">Needs review</span>
										{:else if m.status === 'rejected'}<span class="tag tag-red">Rejected</span>
										{:else if m.locked}<span class="tag tag-green">Published</span>
										{:else if m.game_date}<span class="tag">Scheduled</span>
										{:else}<span class="tag">Approved</span>{/if}
									</td>
									<td class="text-soft whitespace-nowrap">{CATEGORIES[m.category] ?? m.category}</td>
									<td class="num text-soft">{m.difficulty}</td>
									<td class="num whitespace-nowrap text-soft">{m.game_date ? `${shortDate(m.game_date)} · #${m.number}` : '—'}</td>
									<td class="num whitespace-nowrap text-soft">
										{#if m.quality?.scores}
											L{m.quality.scores.logic} F{m.quality.scores.fairness} O{m.quality.scores.originality}
										{:else}—{/if}
									</td>
									<td class="num text-right text-soft">{m.generation_cost_usd ? usd(m.generation_cost_usd, 3) : '—'}</td>
								</tr>
							{/each}
						</tbody>
					</table>
				</div>
				<Pager page={data.page} pages={data.pages} onpage={(p) => nav({ page: p })} />
			{/if}
		{/snippet}
	</Loader>
</div>

<GenerateDialog open={generating} onclose={() => (generating = false)} ondone={() => version++} />
