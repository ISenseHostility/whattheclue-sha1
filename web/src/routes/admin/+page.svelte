<script lang="ts">
	import Loader from '#lib/admin/Loader.svelte';
	import Stat from '#lib/admin/Stat.svelte';
	import type { Overview } from '#lib/admin/types.ts';
	import Notice from '#lib/components/Notice.svelte';
	import { dateTime, longDate, usd } from '#lib/format.ts';

	const taskNames: Record<string, string> = {
		assign_dates: 'Assign mysteries to dates',
		lock_published: 'Lock published mysteries',
		replenish_buffer: 'Refill the buffer',
		cleanup: 'Housekeeping'
	};
</script>

<svelte:head><title>Admin — WhatTheClue</title></svelte:head>

<h1 class="text-3xl">Overview</h1>

<div class="mt-5">
	<Loader path="/admin/overview" poll={15000}>
		{#snippet children(o: Overview)}
			<p class="text-sm text-mute">
				{longDate(o.today)} · {o.timezone} · {o.environment} · version <span class="num">{o.build.version}</span>
				{#if o.build.commit && o.build.commit !== 'unknown'}(<span class="num">{o.build.commit.slice(0, 10)}</span>){/if}
			</p>

			{#if o.alerts.length}
				<div class="mt-4 space-y-2" data-testid="alerts">
					{#each o.alerts as a (a.message)}
						<Notice tone={a.level === 'critical' ? 'bad' : a.level === 'warning' ? 'warn' : 'info'}>{a.message}</Notice>
					{/each}
				</div>
			{/if}

			<h2 class="mt-8 text-xl">Mystery buffer</h2>
			<div class="mt-3 grid grid-cols-2 gap-3 lg:grid-cols-5">
				<Stat
					label="Ready for future days"
					value="{o.buffer_ready} / {o.buffer_target}"
					sub="{o.buffer.scheduled_ahead} scheduled · {o.buffer.approved_unassigned} unassigned"
					tone={o.buffer_ready >= o.buffer_target ? 'good' : o.buffer_ready >= 3 ? 'warn' : 'bad'}
				/>
				<Stat label="Today" value={o.buffer.today_assigned ? 'Published' : 'Missing'} tone={o.buffer.today_assigned ? 'good' : 'bad'} />
				<Stat label="Waiting for review" value={o.buffer.pending_review} tone={o.buffer.pending_review ? 'warn' : 'default'} />
				<Stat label="Generation jobs running" value={o.buffer.active_jobs} sub="{o.job_counts.failed ?? 0} failed · {o.job_counts.succeeded ?? 0} finished" />
				<Stat
					label="AI spend today"
					value={o.budget ? usd(o.budget.spent_usd) : '—'}
					sub={o.budget && o.budget.limit_usd > 0 ? `of ${usd(o.budget.limit_usd)} budget` : 'no budget limit'}
					tone={o.budget?.exhausted ? 'bad' : o.budget?.generation_paused ? 'warn' : 'default'}
				/>
			</div>
			<div class="mt-3 flex flex-wrap gap-2.5">
				<a class="btn btn-sm" href="/admin/mysteries?status=pending_review">Review queue</a>
				<a class="btn btn-sm" href="/admin/schedule">Schedule</a>
				<a class="btn btn-sm" href="/admin/ai">AI dashboard</a>
			</div>

			<h2 class="mt-8 text-xl">Today's activity</h2>
			<div class="mt-3 grid grid-cols-2 gap-3 lg:grid-cols-6">
				<Stat label="Attempts" value={o.activity.attempts_today ?? 0} />
				<Stat label="Solved" value={o.activity.solved_today ?? 0} />
				<Stat label="Guesses" value={o.activity.guesses_today ?? 0} />
				<Stat label="On leaderboard" value={o.activity.leaderboard_today ?? 0} />
				<Stat label="Players" value={o.activity.players ?? 0} sub="all time, incl. guests" />
				<Stat label="Accounts" value={o.activity.users ?? 0} />
			</div>

			<h2 class="mt-8 text-xl">Background tasks</h2>
			<div class="card mt-3 overflow-x-auto">
				<table class="table-wtc">
					<thead>
						<tr><th>Task</th><th>Last run</th><th>Last success</th><th>Status</th></tr>
					</thead>
					<tbody>
						{#each o.tasks as t (t.name)}
							<tr>
								<td class="text-ink">{taskNames[t.name] ?? t.name}</td>
								<td class="num text-mute">{dateTime(t.last_run_at)}</td>
								<td class="num text-mute">{dateTime(t.last_ok_at)}</td>
								<td>
									{#if t.last_error}<span class="tag tag-red" title={t.last_error}>Failing</span>
										<span class="ml-2 text-sm text-red">{t.last_error}</span>
									{:else}<span class="tag tag-green">OK</span>{/if}
								</td>
							</tr>
						{:else}
							<tr><td colspan="4" class="text-mute">No task has run yet.</td></tr>
						{/each}
					</tbody>
				</table>
			</div>
		{/snippet}
	</Loader>
</div>
