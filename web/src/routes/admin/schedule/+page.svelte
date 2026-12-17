<script lang="ts">
	import Loader from '#lib/admin/Loader.svelte';
	import { CATEGORIES, type ScheduleDay } from '#lib/admin/types.ts';
	import Notice from '#lib/components/Notice.svelte';
	import { longDate } from '#lib/format.ts';

	interface Schedule {
		today: string;
		days: ScheduleDay[];
		unscheduled_approved: number;
	}
</script>

<svelte:head><title>Schedule — Admin — WhatTheClue</title></svelte:head>

<h1 class="text-3xl">Schedule</h1>
<p class="mt-2 max-w-2xl text-soft">
	One mystery per day. Approved mysteries are assigned to free dates automatically, keeping categories varied. Open a mystery to move it to a specific date. Past and current days are locked.
</p>

<div class="mt-5">
	<Loader path="/admin/schedule" poll={20000}>
		{#snippet children(s: Schedule)}
			{@const gaps = s.days.filter((d) => d.date >= s.today && !d.mystery_id).length}
			{#if !s.days.find((d) => d.date === s.today)?.mystery_id}
				<Notice tone="bad" class="mb-4">There is no mystery for today. Approve or schedule one now.</Notice>
			{/if}
			<p class="mb-3 text-sm text-mute">
				{s.unscheduled_approved} approved and waiting for a date · {gaps} open {gaps === 1 ? 'day' : 'days'} in the window shown
			</p>
			<div class="card overflow-x-auto">
				<table class="table-wtc" data-testid="schedule">
					<thead>
						<tr><th>Date</th><th>#</th><th>Mystery</th><th>Category</th><th>Diff.</th><th>State</th></tr>
					</thead>
					<tbody>
						{#each s.days as d (d.date)}
							<tr class={d.date === s.today ? 'bg-amber-soft' : ''} data-date={d.date}>
								<td class="whitespace-nowrap {d.date < s.today ? 'text-mute' : 'text-ink'}">
									{longDate(d.date)}
									{#if d.date === s.today}<span class="tag tag-amber ml-1">Today</span>{/if}
								</td>
								<td class="num text-mute">{d.number ?? '—'}</td>
								<td class="min-w-[12rem]">
									{#if d.mystery_id}
										<a class="text-ink hover:text-amber" href="/admin/mysteries/{d.mystery_id}">{d.title}</a>
									{:else if d.date >= s.today}
										<span class="text-red">Nothing scheduled</span>
									{:else}
										<span class="text-mute">—</span>
									{/if}
								</td>
								<td class="whitespace-nowrap text-soft">{d.category ? (CATEGORIES[d.category] ?? d.category) : ''}</td>
								<td class="num text-soft">{d.difficulty ?? ''}</td>
								<td>
									{#if d.locked}<span class="tag tag-green">Published</span>
									{:else if d.mystery_id}<span class="tag">Scheduled</span>{/if}
								</td>
							</tr>
						{/each}
					</tbody>
				</table>
			</div>
		{/snippet}
	</Loader>
</div>
