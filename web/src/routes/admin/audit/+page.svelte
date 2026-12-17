<script lang="ts">
	import Loader from '#lib/admin/Loader.svelte';
	import { dateTime } from '#lib/format.ts';

	interface Event {
		id: number;
		at: string;
		actor: string;
		action: string;
		target_type: string;
		target_id: string;
		details: Record<string, unknown> | null;
	}
	const describe = (d: Event['details']) =>
		d
			? Object.entries(d)
					.filter(([, v]) => v !== '' && v !== null)
					.map(([k, v]) => `${k}: ${typeof v === 'object' ? JSON.stringify(v) : v}`)
					.join(' · ')
			: '';
</script>

<svelte:head><title>Audit log — Admin — WhatTheClue</title></svelte:head>

<h1 class="text-3xl">Audit log</h1>
<p class="mt-2 text-soft">The most recent administrative actions.</p>

<div class="mt-5">
	<Loader path="/admin/audit">
		{#snippet children(d: { events: Event[] })}
			<div class="card overflow-x-auto">
				<table class="table-wtc" data-testid="audit">
					<thead><tr><th>When</th><th>Who</th><th>Action</th><th>Details</th></tr></thead>
					<tbody>
						{#each d.events as e (e.id)}
							<tr>
								<td class="num whitespace-nowrap text-mute">{dateTime(e.at)}</td>
								<td class="text-ink">{e.actor}</td>
								<td class="num whitespace-nowrap">
									{#if e.target_type === 'mystery'}<a class="link" href="/admin/mysteries/{e.target_id}">{e.action}</a>{:else}{e.action}{/if}
								</td>
								<td class="text-sm text-soft">{describe(e.details)}</td>
							</tr>
						{:else}
							<tr><td colspan="4" class="text-mute">Nothing has been recorded yet.</td></tr>
						{/each}
					</tbody>
				</table>
			</div>
		{/snippet}
	</Loader>
</div>
