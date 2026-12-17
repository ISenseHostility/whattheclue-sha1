<script lang="ts">
	import GenerateDialog from '#lib/admin/GenerateDialog.svelte';
	import Loader from '#lib/admin/Loader.svelte';
	import Stat from '#lib/admin/Stat.svelte';
	import type { UsageResponse } from '#lib/admin/types.ts';
	import Notice from '#lib/components/Notice.svelte';
	import { compact, dateTime, percent, shortDate, usd } from '#lib/format.ts';

	let generating = $state(false);
	let version = $state(0);

	const purposes: Record<string, string> = {
		evaluation: 'Guess evaluation',
		evaluation_fallback: 'Guess evaluation (fallback)',
		generation: 'Mystery generation',
		blind_solve: 'Blind solve',
		critique: 'Editorial review',
		repair: 'Repair / revision',
		benchmark: 'Benchmark'
	};
	const ms = (v: number) => (v >= 10_000 ? (v / 1000).toFixed(1) + ' s' : Math.round(v) + ' ms');
	// Counts are keyed "status:source"; this dashboard is about AI-generated mysteries.
	const count = (c: Record<string, number>, status: string) => c[`${status}:ai`] ?? 0;
</script>

<svelte:head><title>AI & costs — Admin — WhatTheClue</title></svelte:head>

<div class="flex flex-wrap items-center justify-between gap-3">
	<h1 class="text-3xl">AI & costs</h1>
	<button class="btn btn-primary btn-sm" onclick={() => (generating = true)}>Generate mysteries</button>
</div>

<div class="mt-5">
	<Loader path="/admin/ai-usage" {version} poll={20000}>
		{#snippet children(d: UsageResponse)}
			{@const u = d.usage}
			{@const peak = Math.max(0.000001, ...u.daily.map((x) => x.cost_usd))}
			{#if d.ai.provider === 'mock'}
				<Notice tone="warn" class="mb-4">
					Mock provider: requests go to a local simulator of the Anthropic API. Token counts and costs below are simulated, not billed.
				</Notice>
			{/if}
			{#if d.budget?.exhausted}
				<Notice tone="bad" class="mb-4">Today's AI budget is used up. Guess evaluation is paused until midnight.</Notice>
			{:else if d.budget?.generation_paused}
				<Notice tone="warn" class="mb-4">Mystery generation is paused for today to protect the budget for guess evaluation.</Notice>
			{/if}

			<div class="grid grid-cols-2 gap-3 lg:grid-cols-4" data-testid="ai-stats">
				<Stat
					label="Spend today"
					value={usd(u.spend_today_usd)}
					sub={d.budget && d.budget.limit_usd > 0 ? `${percent(d.budget.spent_usd / d.budget.limit_usd)} of ${usd(d.budget.limit_usd)} budget` : 'no daily budget'}
					tone={d.budget?.exhausted ? 'bad' : 'default'}
				/>
				<Stat label="Spend this month" value={usd(u.spend_month_usd)} sub="{compact(u.requests_30d)} requests in 30 days" />
				<Stat label="Avg. cost per guess" value={usd(u.avg_cost_per_guess_usd, 5)} sub="{compact(u.guesses_30d)} guesses · {compact(u.evaluation_requests_30d)} model calls" />
				<Stat label="Prompt cache hit rate" value={percent(u.cache_hit_rate)} sub="input tokens read from cache" tone={u.cache_hit_rate > 0.5 ? 'good' : 'default'} />
				<Stat label="Verdict cache hit rate" value={percent(u.evaluation_cache_hit_rate)} sub="guesses answered without a model call" />
				<Stat label="Failed requests" value={u.failures_24h} sub="last 24 h · {u.failures_30d} in 30 days" tone={u.failures_24h > 0 ? 'warn' : 'good'} />
				<Stat label="Mysteries generated" value={count(d.mystery_counts, 'approved') + count(d.mystery_counts, 'pending_review') + count(d.mystery_counts, 'rejected')} sub="{count(d.mystery_counts, 'rejected')} rejected · {count(d.mystery_counts, 'pending_review')} awaiting review" />
				<Stat
					label="Buffer"
					value="{d.buffer.scheduled_ahead + d.buffer.approved_unassigned} / {d.buffer_target}"
					sub="approved mysteries for future days"
					tone={d.buffer.scheduled_ahead + d.buffer.approved_unassigned >= d.buffer_target ? 'good' : 'warn'}
				/>
			</div>

			<section class="card mt-5 p-5" aria-labelledby="daily-heading">
				<h2 id="daily-heading" class="eyebrow">Daily spend · last 30 days</h2>
				{#if u.daily.length === 0}
					<p class="mt-3 text-soft">No AI requests recorded yet.</p>
				{:else}
					<div class="mt-4 flex h-36 items-end gap-1" role="img" aria-label="Bar chart of daily AI spend">
						{#each u.daily as day (day.date)}
							<div class="group relative flex h-full max-w-8 min-w-[6px] flex-1 items-end" title="{shortDate(day.date)}: {usd(day.cost_usd, 4)} · {day.requests} requests">
								<div class="w-full rounded-t bg-amber/80 group-hover:bg-amber" style:height="{Math.max(2, (day.cost_usd / peak) * 100)}%"></div>
							</div>
						{/each}
					</div>
					<div class="mt-1.5 flex justify-between text-xs text-mute">
						<span>{shortDate(u.daily[0].date)}</span>
						<span>peak {usd(peak, 3)}</span>
						<span>{shortDate(u.daily[u.daily.length - 1].date)}</span>
					</div>
				{/if}
			</section>

			<h2 class="mt-8 text-xl">Tokens by model and task</h2>
			<div class="card mt-3 overflow-x-auto">
				<table class="table-wtc" data-testid="usage-by-model">
					<thead>
						<tr>
							<th>Model</th><th>Task</th><th class="text-right">Calls</th><th class="text-right">Input</th><th class="text-right">Cache write</th>
							<th class="text-right">Cache read</th><th class="text-right">Output</th><th class="text-right" title="Thinking tokens are part of the output count">Thinking</th><th class="text-right">Cost</th>
						</tr>
					</thead>
					<tbody>
						{#each u.by_model as r (r.model + r.purpose)}
							<tr>
								<td class="num text-ink whitespace-nowrap">{r.model}</td>
								<td class="whitespace-nowrap text-soft">{purposes[r.purpose] ?? r.purpose}</td>
								<td class="num text-right">{compact(r.requests)}</td>
								<td class="num text-right">{compact(r.input_tokens)}</td>
								<td class="num text-right">{compact(r.cache_write_tokens)}</td>
								<td class="num text-right">{compact(r.cache_read_tokens)}</td>
								<td class="num text-right">{compact(r.output_tokens)}</td>
								<td class="num text-right text-mute">{compact(r.thinking_tokens)}</td>
								<td class="num text-right text-ink">{usd(r.cost_usd, 4)}</td>
							</tr>
						{:else}
							<tr><td colspan="9" class="text-mute">No usage in the last 30 days.</td></tr>
						{/each}
					</tbody>
				</table>
			</div>
			<p class="mt-2 text-xs text-mute">
				Last 30 days. Input excludes cached tokens; cache writes and reads are billed at their own rates. Thinking tokens are part of the output count, not added to it.
			</p>

			<div class="mt-8 grid gap-5 lg:grid-cols-2">
				<section>
					<h2 class="text-xl">Latency</h2>
					<div class="card mt-3 overflow-x-auto">
						<table class="table-wtc">
							<thead><tr><th>Task</th><th class="text-right">Calls</th><th class="text-right">Avg</th><th class="text-right">p50</th><th class="text-right">p95</th><th class="text-right">p99</th></tr></thead>
							<tbody>
								{#each u.latency as l (l.purpose)}
									<tr>
										<td class="text-soft whitespace-nowrap">{purposes[l.purpose] ?? l.purpose}</td>
										<td class="num text-right">{compact(l.count)}</td>
										<td class="num text-right">{ms(l.avg_ms)}</td>
										<td class="num text-right">{ms(l.p50_ms)}</td>
										<td class="num text-right">{ms(l.p95_ms)}</td>
										<td class="num text-right">{ms(l.p99_ms)}</td>
									</tr>
								{:else}
									<tr><td colspan="6" class="text-mute">No successful requests yet.</td></tr>
								{/each}
							</tbody>
						</table>
					</div>
				</section>

				<section>
					<h2 class="text-xl">Failures</h2>
					<div class="card mt-3 p-4">
						{#if u.failure_kinds.length === 0}
							<p class="text-soft">No failed requests in the last 30 days.</p>
						{:else}
							<div class="flex flex-wrap gap-2">
								{#each u.failure_kinds as f (f.kind)}<span class="tag tag-red">{f.kind} · {f.count}</span>{/each}
							</div>
							<ul class="mt-3 space-y-1.5 text-sm">
								{#each u.recent_failures.slice(0, 8) as f, i (i)}
									<li class="flex flex-wrap gap-x-3 text-soft">
										<span class="num text-mute">{dateTime(f.at)}</span>
										<span>{purposes[f.purpose] ?? f.purpose}</span>
										<span class="text-red">{f.kind}{f.http_status ? ` (${f.http_status})` : ''}</span>
										{#if f.request_id}<span class="num text-mute">{f.request_id}</span>{/if}
									</li>
								{/each}
							</ul>
						{/if}
					</div>
				</section>
			</div>

			<h2 class="mt-8 text-xl">Generation cost per mystery</h2>
			<div class="card mt-3 overflow-x-auto">
				<table class="table-wtc">
					<thead><tr><th>Mystery</th><th>Status</th><th class="text-right">Requests</th><th class="text-right">Cost</th></tr></thead>
					<tbody>
						{#each u.generation_costs as g (g.mystery_id)}
							<tr>
								<td><a class="text-ink hover:text-amber" href="/admin/mysteries/{g.mystery_id}">{g.title}</a></td>
								<td><span class="tag {g.status === 'rejected' ? 'tag-red' : g.status === 'pending_review' ? 'tag-amber' : 'tag-green'}">{g.status === 'pending_review' ? 'needs review' : g.status}</span></td>
								<td class="num text-right">{g.requests}</td>
								<td class="num text-right text-ink">{usd(g.cost_usd, 4)}</td>
							</tr>
						{:else}
							<tr><td colspan="4" class="text-mute">No generated mysteries yet.</td></tr>
						{/each}
					</tbody>
				</table>
			</div>

			<h2 class="mt-8 text-xl">Current configuration</h2>
			<div class="card mt-3 overflow-x-auto" data-testid="ai-config">
				<table class="table-wtc">
					<thead><tr><th>Task</th><th>Model</th><th>Effort</th><th class="text-right">Max tokens</th></tr></thead>
					<tbody>
						<tr><td class="text-soft">Mystery generation</td><td class="num text-ink">{d.ai.generation.model}</td><td class="num">{d.ai.generation.effort}</td><td class="num text-right">{d.ai.generation.max_tokens}</td></tr>
						<tr><td class="text-soft">Critical review</td><td class="num text-ink">{d.ai.validation.model}</td><td class="num">{d.ai.validation.effort}</td><td class="num text-right">{d.ai.validation.max_tokens}</td></tr>
						<tr><td class="text-soft">Guess evaluation</td><td class="num text-ink">{d.ai.evaluation.model}</td><td class="num">{d.ai.evaluation.effort}</td><td class="num text-right">{d.ai.evaluation.max_tokens}</td></tr>
						{#if d.ai.fallback_enabled && d.ai.fallback}
							<tr><td class="text-soft">Evaluation fallback</td><td class="num text-ink">{d.ai.fallback.model}</td><td class="num">{d.ai.fallback.effort}</td><td class="num text-right">{d.ai.fallback.max_tokens}</td></tr>
						{/if}
					</tbody>
				</table>
			</div>
			<dl class="mt-3 grid gap-x-6 gap-y-1.5 text-sm sm:grid-cols-2 lg:grid-cols-3">
				{#each [['Provider', d.ai.provider], ['Evaluation fallback', d.ai.fallback_enabled ? 'enabled' : 'disabled'], ['Prompt caching', d.ai.prompt_caching_enabled ? 'on' : 'off'], ['Verdict cache', d.ai.evaluation_cache_enabled ? 'on' : 'off'], ['Automatic generation', d.ai.generation_enabled ? 'on' : 'off'], ['Auto-approve', d.ai.auto_approve ? 'on' : 'off (manual review)'], ['Buffer target', `${d.ai.buffer_days} days`], ['Daily budget', d.ai.daily_budget_usd > 0 ? usd(d.ai.daily_budget_usd) : 'unlimited'], ['Generation share of budget', percent(d.ai.generation_budget_share)], ['Max concurrent requests', d.ai.max_concurrent_requests], ['Generation timeout', `${d.ai.generation_timeout_seconds} s`], ['Evaluation timeout', `${d.ai.evaluation_timeout_seconds} s`], ['Prompt versions', `${d.ai.generation_prompt_version} · ${d.ai.evaluation_prompt_version}`]] as [k, v] (k)}
					<div class="flex justify-between gap-3 border-b border-line py-1.5">
						<dt class="text-mute">{k}</dt>
						<dd class="num text-right text-soft">{v}</dd>
					</div>
				{/each}
			</dl>
			<p class="mt-3 text-xs text-mute">Models and limits are set through environment variables and take effect after a restart.</p>
		{/snippet}
	</Loader>
</div>

<GenerateDialog open={generating} onclose={() => (generating = false)} ondone={() => version++} />
