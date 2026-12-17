<script lang="ts">
	import GenerateDialog from '#lib/admin/GenerateDialog.svelte';
	import Loader from '#lib/admin/Loader.svelte';
	import { CATEGORIES, type Job } from '#lib/admin/types.ts';
	import { api, ApiError } from '#lib/api.ts';
	import { dateTime, usd } from '#lib/format.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	let version = $state(0);
	let generating = $state(false);

	async function act(job: Job, what: 'retry' | 'cancel') {
		try {
			await api.post(`/admin/jobs/${job.id}/${what}`);
			toasts.show(what === 'retry' ? 'Job queued again.' : 'Job cancelled.', 'good');
			version++;
		} catch (err) {
			toasts.show(err instanceof ApiError ? err.message : 'That did not work.', 'bad');
		}
	}

	const tone: Record<string, string> = { succeeded: 'tag-green', failed: 'tag-red', running: 'tag-amber', queued: '', cancelled: '' };
	const outcomes: Record<string, string> = {
		approved: 'Approved',
		pending_review: 'Sent to review',
		rejected: 'Rejected by quality gate',
		revised: 'Revised',
		revision_rejected: 'Revision rejected'
	};
</script>

<svelte:head><title>Generation jobs — Admin — WhatTheClue</title></svelte:head>

<div class="flex flex-wrap items-center justify-between gap-3">
	<h1 class="text-3xl">Generation jobs</h1>
	<button class="btn btn-primary btn-sm" onclick={() => (generating = true)}>Generate mysteries</button>
</div>

<div class="mt-5">
	<Loader path="/admin/jobs" {version} poll={5000}>
		{#snippet children(d: { jobs: Job[]; counts: Record<string, number> })}
			<div class="mb-3 flex flex-wrap gap-2 text-sm">
				{#each Object.entries(d.counts) as [k, v] (k)}<span class="tag {tone[k] ?? ''}">{k} · {v}</span>{/each}
			</div>
			<div class="card overflow-x-auto">
				<table class="table-wtc" data-testid="jobs">
					<thead>
						<tr><th>Created</th><th>Trigger</th><th>Status</th><th>Result</th><th class="text-right">Tries</th><th class="text-right">Cost</th><th></th></tr>
					</thead>
					<tbody>
						{#each d.jobs as j (j.id)}
							<tr data-status={j.status}>
								<td class="num whitespace-nowrap text-mute">{dateTime(j.created_at)}</td>
								<td class="whitespace-nowrap text-soft">
									{j.trigger === 'buffer' ? 'Automatic' : j.trigger === 'revise' ? 'Revision' : 'Manual'}
									{#if j.category}<span class="text-mute"> · {CATEGORIES[j.category] ?? j.category}</span>{/if}
								</td>
								<td><span class="tag {tone[j.status] ?? ''}">{j.status}</span></td>
								<td class="min-w-[12rem] text-sm">
									{#if j.result_mystery_id}
										<a class="link" href="/admin/mysteries/{j.result_mystery_id}">{outcomes[j.outcome ?? ''] ?? j.outcome ?? 'Open mystery'}</a>
									{:else if j.outcome}
										<span class="text-soft">{outcomes[j.outcome] ?? j.outcome}</span>
									{/if}
									{#if j.last_error}<span class="block text-red">{j.last_error}</span>{/if}
								</td>
								<td class="num text-right">{j.attempts}/{j.max_attempts}</td>
								<td class="num text-right">{j.cost_usd ? usd(j.cost_usd, 4) : '—'}</td>
								<td class="text-right whitespace-nowrap">
									{#if j.status === 'failed' || j.status === 'cancelled'}
										<button class="btn btn-sm" onclick={() => act(j, 'retry')}>Retry</button>
									{:else if j.status === 'queued'}
										<button class="btn btn-sm" onclick={() => act(j, 'cancel')}>Cancel</button>
									{/if}
								</td>
							</tr>
						{:else}
							<tr><td colspan="7" class="text-mute">No generation jobs yet.</td></tr>
						{/each}
					</tbody>
				</table>
			</div>
		{/snippet}
	</Loader>
</div>

<GenerateDialog open={generating} onclose={() => (generating = false)} ondone={() => version++} />
