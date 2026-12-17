<script lang="ts">
	import { page } from '$app/state';
	import MysteryForm, { type Draft } from '#lib/admin/MysteryForm.svelte';
	import { toPayload } from '#lib/admin/payload.ts';
	import { CATEGORIES, type MysteryDetail } from '#lib/admin/types.ts';
	import { api, ApiError } from '#lib/api.ts';
	import Dialog from '#lib/components/Dialog.svelte';
	import Difficulty from '#lib/components/Difficulty.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import { dateTime, longDate, usd } from '#lib/format.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	const id = $derived(page.params.id);

	let m = $state<MysteryDetail | null>(null);
	let error = $state('');
	let busy = $state('');
	let editing = $state(false);
	let draft = $state<Draft | null>(null);
	let issues = $state<string[]>([]);

	let rejectOpen = $state(false);
	let rejectReason = $state('');
	let reviseOpen = $state(false);
	let reviseText = $state('');
	let scheduleDate = $state('');

	let testGuess = $state('');
	let testBusy = $state(false);
	let testResult = $state<{ identified: number[]; partial?: number[]; assessment: string; model: string } | null>(null);
	let testError = $state('');

	async function load() {
		try {
			m = await api.get<MysteryDetail>(`/admin/mysteries/${id}`);
			error = '';
			scheduleDate = m.game_date ?? '';
		} catch (err) {
			error = err instanceof ApiError ? err.message : 'Could not load the mystery.';
		}
	}

	$effect(() => {
		void id;
		m = null;
		editing = false;
		testResult = null;
		void load();
	});

	async function act(name: string, fn: () => Promise<unknown>, done: string) {
		if (busy) return;
		busy = name;
		try {
			await fn();
			toasts.show(done, 'good');
			await load();
		} catch (err) {
			toasts.show(err instanceof ApiError ? err.message : 'That did not work.', 'bad', 6000);
		} finally {
			busy = '';
		}
	}

	const approve = () => act('approve', () => api.post(`/admin/mysteries/${id}/approve`), 'Approved. It will be scheduled automatically.');
	const reject = () =>
		act('reject', () => api.post(`/admin/mysteries/${id}/reject`, { reason: rejectReason }), 'Rejected.').then(() => (rejectOpen = false));
	const revise = () =>
		act('revise', () => api.post(`/admin/mysteries/${id}/revise`, { instructions: reviseText }), 'Revision queued. It will reappear in the review queue.').then(
			() => (reviseOpen = false)
		);
	const schedule = () => act('schedule', () => api.post(`/admin/mysteries/${id}/schedule`, { date: scheduleDate }), 'Scheduled.');
	const unschedule = () => act('unschedule', () => api.del(`/admin/mysteries/${id}/schedule`), 'Removed from the schedule.');

	function startEdit() {
		if (!m) return;
		draft = {
			title: m.title,
			category: m.category,
			difficulty: m.difficulty,
			story: m.story,
			question: m.question,
			premise_summary: m.premise_summary,
			fragments: m.fragments.map((f) => ({
				body: f.body,
				required_facts: [...f.required_facts],
				optional_facts: [...(f.optional_facts ?? [])],
				criteria: f.criteria
			}))
		};
		issues = [];
		editing = true;
	}

	async function save(d: Draft) {
		busy = 'save';
		issues = [];
		try {
			m = await api.put<MysteryDetail>(`/admin/mysteries/${id}`, toPayload(d));
			editing = false;
			toasts.show('Saved.', 'good');
		} catch (err) {
			if (err instanceof ApiError) issues = err.fields.mystery ? err.fields.mystery.split('\n') : [err.message];
			else throw err;
		} finally {
			busy = '';
		}
	}

	async function runTest(e: Event) {
		e.preventDefault();
		if (testBusy) return;
		testBusy = true;
		testError = '';
		testResult = null;
		try {
			testResult = await api.post(`/admin/mysteries/${id}/test-guess`, { guess: testGuess });
		} catch (err) {
			testError = err instanceof ApiError ? err.message : 'The test failed.';
		} finally {
			testBusy = false;
		}
	}

	const scoreNames = ['logic', 'fairness', 'originality', 'surprise', 'clarity', 'discoverability'];
</script>

<svelte:head><title>{m?.title ?? 'Mystery'} — Admin — WhatTheClue</title></svelte:head>

<a class="btn btn-ghost btn-sm -ml-2" href="/admin/mysteries">← Mysteries</a>

{#if error}
	<Notice tone="bad" class="mt-4">{error}</Notice>
{:else if !m}
	<div class="skeleton mt-4 h-64"></div>
{:else if editing && draft}
	<h1 class="mt-2 text-3xl">Edit mystery</h1>
	<div class="card mt-5 p-5 sm:p-7">
		<MysteryForm bind:draft {issues} busy={busy === 'save'} submitLabel="Save changes" onsubmit={save} oncancel={() => (editing = false)} />
	</div>
{:else}
	<div class="mt-2 flex flex-wrap items-start justify-between gap-4">
		<div>
			<div class="flex flex-wrap items-center gap-2">
				{#if m.status === 'pending_review'}<span class="tag tag-amber" data-testid="mystery-status">Needs review</span>
				{:else if m.status === 'rejected'}<span class="tag tag-red" data-testid="mystery-status">Rejected</span>
				{:else if m.published}<span class="tag tag-green" data-testid="mystery-status">Published</span>
				{:else if m.game_date}<span class="tag" data-testid="mystery-status">Scheduled</span>
				{:else}<span class="tag" data-testid="mystery-status">Approved</span>{/if}
				<span class="tag">{m.source}</span>
				<span class="tag">{CATEGORIES[m.category] ?? m.category}</span>
				<Difficulty level={m.difficulty} />
			</div>
			<h1 class="mt-3 text-3xl">{m.title}</h1>
			<p class="mt-1 text-sm text-mute">
				Created {dateTime(m.created_at)}
				{#if m.game_date}· {m.published ? 'published' : 'scheduled for'} {longDate(m.game_date)} as #{m.number}{/if}
			</p>
		</div>
		{#if m.kind !== 'tutorial'}
			<div class="flex flex-wrap gap-2">
				{#if !m.published}
					<button class="btn btn-sm" onclick={startEdit}>Edit</button>
					<button class="btn btn-sm" onclick={() => (reviseOpen = true)} data-testid="revise-open">Revise with AI</button>
				{/if}
				{#if m.status !== 'approved'}
					<button class="btn btn-primary btn-sm" onclick={approve} disabled={!!busy || m.structural_issues.length > 0} data-testid="approve">Approve</button>
				{/if}
				{#if m.status !== 'rejected' && !m.published}
					<button class="btn btn-danger btn-sm" onclick={() => (rejectOpen = true)} data-testid="reject-open">Reject</button>
				{/if}
			</div>
		{/if}
	</div>

	{#if m.published}
		<Notice class="mt-4">This mystery has been published. Its content is locked and can no longer be changed.</Notice>
	{/if}
	{#if m.rejection_reason}
		<Notice tone="bad" class="mt-4"><strong>Rejected:</strong> {m.rejection_reason}</Notice>
	{/if}
	{#if m.structural_issues.length}
		<Notice tone="warn" class="mt-4">
			<p class="font-medium">Structural problems (must be fixed before approval):</p>
			<ul class="mt-1 list-disc pl-5">
				{#each m.structural_issues as issue (issue)}<li>{issue}</li>{/each}
			</ul>
		</Notice>
	{/if}

	<div class="mt-6 grid gap-5 lg:grid-cols-[1fr_20rem]">
		<div class="min-w-0 space-y-5">
			<section class="card p-5 sm:p-6" aria-labelledby="preview-heading">
				<h2 id="preview-heading" class="eyebrow">Player's view</h2>
				<p class="mt-3 font-serif text-xl leading-relaxed text-ink">{m.story}</p>
				<p class="mt-3 font-serif text-xl text-amber italic">{m.question}</p>
				<p class="mt-4 border-t border-line pt-3 text-sm text-mute"><span class="eyebrow">Premise</span> · {m.premise_summary}</p>
			</section>

			<section class="card p-5 sm:p-6" aria-labelledby="solution-heading">
				<h2 id="solution-heading" class="eyebrow">Hidden solution · {m.fragments.length} parts</h2>
				<ol class="mt-3 space-y-4">
					{#each m.fragments as f, i (i)}
						<li class="rounded-xl border p-4 {testResult?.identified.includes(i + 1) ? 'border-green bg-green-soft' : testResult?.partial?.includes(i + 1) ? 'border-amber bg-amber-soft' : 'border-line'}">
							<p class="eyebrow">
								Part {i + 1}
								{#if testResult?.identified.includes(i + 1)}<span class="text-green"> · identified by the test guess</span>
								{:else if testResult?.partial?.includes(i + 1)}<span class="text-amber"> · partially matched (not revealed)</span>{/if}
							</p>
							<p class="mt-1.5 font-serif text-lg text-ink">{f.body}</p>
							<dl class="mt-3 grid gap-3 text-sm sm:grid-cols-2">
								<div>
									<dt class="font-medium text-soft">Required facts</dt>
									<dd><ul class="mt-1 list-disc pl-5 text-soft">{#each f.required_facts as x (x)}<li>{x}</li>{/each}</ul></dd>
								</div>
								<div>
									<dt class="font-medium text-soft">Optional details</dt>
									<dd>
										{#if f.optional_facts?.length}
											<ul class="mt-1 list-disc pl-5 text-mute">{#each f.optional_facts as x (x)}<li>{x}</li>{/each}</ul>
										{:else}<span class="text-mute">—</span>{/if}
									</dd>
								</div>
							</dl>
							<p class="mt-3 text-sm text-mute"><span class="font-medium text-soft">Criteria:</span> {f.criteria}</p>
						</li>
					{/each}
				</ol>
			</section>

			<section class="card p-5 sm:p-6" aria-labelledby="test-heading">
				<h2 id="test-heading" class="eyebrow">Test the referee</h2>
				<p class="mt-2 text-sm text-soft">Send a guess to the evaluation model exactly as a player's guess would be judged. Nothing is stored.</p>
				<form class="mt-3 flex flex-col gap-2.5 sm:flex-row" onsubmit={runTest}>
					<label class="sr-only" for="test-guess">Test guess</label>
					<input id="test-guess" class="field" bind:value={testGuess} maxlength="300" placeholder="Type a guess…" required data-testid="test-guess-input" />
					<button class="btn" disabled={testBusy} data-testid="test-guess-submit">{#if testBusy}<span class="spinner"></span>{/if} Evaluate</button>
				</form>
				{#if testError}<Notice tone="bad" class="mt-3">{testError}</Notice>{/if}
				{#if testResult}
					<p class="mt-3 text-sm text-soft" data-testid="test-guess-result">
						Identified: <strong class="num text-ink">{testResult.identified.length ? testResult.identified.join(', ') : 'none'}</strong>
						· assessment <span class="num">{testResult.assessment}</span> · model <span class="num">{testResult.model}</span>
					</p>
				{/if}
			</section>

			{#if m.reviews.length}
				<section class="card p-5 sm:p-6" aria-labelledby="reviews-heading">
					<h2 id="reviews-heading" class="eyebrow">Review history</h2>
					<ol class="mt-3 space-y-4">
						{#each m.reviews as r (r.id)}
							<li class="border-l-2 border-line-strong pl-4">
								<p class="text-sm text-mute">
									<span class="font-medium text-ink">{r.stage === 'blind_solve' ? 'Blind solve' : r.stage === 'critique' ? 'Editorial review' : 'Administrator'}</span>
									· round {r.round}
									{#if r.verdict}· <span class="{r.verdict === 'approve' ? 'text-green' : r.verdict === 'reject' ? 'text-red' : 'text-amber'}">{r.verdict}</span>{/if}
									{#if r.model}· <span class="num">{r.model}</span>{/if}
									· {dateTime(r.created_at)}
								</p>
								{#if r.stage === 'blind_solve' && r.details?.explanations}
									<ul class="mt-1.5 list-disc space-y-1 pl-5 text-sm text-soft">
										{#each r.details.explanations as ex, n (n)}
											<li>{ex.explanation} <span class="text-mute">({ex.plausibility})</span></li>
										{/each}
									</ul>
								{:else if r.stage === 'critique' && r.details?.critique}
									{@const c = r.details.critique}
									<p class="mt-1.5 text-sm text-soft">{c.summary}</p>
									{#if c.required_changes?.length}
										<ul class="mt-1.5 list-disc pl-5 text-sm text-soft">
											{#each c.required_changes as ch (ch)}<li>{ch}</li>{/each}
										</ul>
									{/if}
									{#if c.alternative_explanations?.length}
										<p class="mt-1.5 text-sm text-mute">Alternative explanations: {c.alternative_explanations.join(' · ')}</p>
									{/if}
									{#if r.details.gate_reasons?.length}
										<p class="mt-1.5 text-sm text-red">Quality gate: {r.details.gate_reasons.join(' · ')}</p>
									{/if}
								{:else if r.details?.reason || r.details?.note}
									<p class="mt-1.5 text-sm text-soft">{r.details.reason ?? r.details.note}</p>
								{/if}
							</li>
						{/each}
					</ol>
				</section>
			{/if}
		</div>

		<aside class="space-y-5">
			{#if m.kind !== 'tutorial'}
				<section class="card p-5" aria-labelledby="schedule-heading">
					<h2 id="schedule-heading" class="eyebrow">Schedule</h2>
					{#if m.published}
						<p class="mt-2 text-soft">Published on {longDate(m.game_date!)}.</p>
					{:else if m.status !== 'approved'}
						<p class="mt-2 text-sm text-soft">Approve the mystery before scheduling it.</p>
					{:else}
						<p class="mt-2 text-sm text-soft">
							{m.game_date ? `Scheduled for ${longDate(m.game_date)}.` : 'Not scheduled. Approved mysteries are assigned to free dates automatically.'}
						</p>
						<form class="mt-3 space-y-2.5" onsubmit={(e) => { e.preventDefault(); void schedule(); }}>
							<label class="label" for="schedule-date">Publish on</label>
							<input id="schedule-date" class="field" type="date" bind:value={scheduleDate} required data-testid="schedule-date" />
							<div class="flex flex-wrap gap-2">
								<button class="btn btn-sm" disabled={!!busy} data-testid="schedule-save">{m.game_date ? 'Move' : 'Schedule'}</button>
								{#if m.game_date}
									<button type="button" class="btn btn-ghost btn-sm" onclick={unschedule} disabled={!!busy}>Unschedule</button>
								{/if}
							</div>
						</form>
					{/if}
				</section>
			{/if}

			{#if m.quality?.scores}
				<section class="card p-5" aria-labelledby="quality-heading">
					<h2 id="quality-heading" class="eyebrow">Quality assessment</h2>
					<dl class="mt-3 space-y-1.5">
						{#each scoreNames as k (k)}
							<div class="flex items-center justify-between gap-3 text-sm">
								<dt class="text-soft capitalize">{k}</dt>
								<dd class="flex items-center gap-2">
									<span class="flex gap-[3px]" aria-hidden="true">
										{#each [1, 2, 3, 4, 5] as i (i)}
											<span class="h-1.5 w-4 rounded-full {i <= (m.quality.scores?.[k] ?? 0) ? 'bg-amber' : 'bg-line-strong'}"></span>
										{/each}
									</span>
									<span class="num w-3 text-ink">{m.quality.scores[k] ?? '—'}</span>
								</dd>
							</div>
						{/each}
					</dl>
					<p class="mt-3 text-sm text-soft">{m.quality.summary}</p>
					<p class="mt-2 text-xs text-mute">
						Decision: {m.quality.decision} · {m.quality.rounds} round{m.quality.rounds === 1 ? '' : 's'} · uniqueness {m.quality.solution_uniqueness}
					</p>
					{#if m.quality.gate_reasons?.length}
						<ul class="mt-2 list-disc pl-5 text-sm text-red">
							{#each m.quality.gate_reasons as g (g)}<li>{g}</li>{/each}
						</ul>
					{/if}
				</section>
			{/if}

			{#if m.generation && Object.keys(m.generation).length}
				<section class="card p-5" aria-labelledby="gen-heading">
					<h2 id="gen-heading" class="eyebrow">Generation</h2>
					<dl class="mt-3 space-y-1.5 text-sm">
						{#each Object.entries(m.generation).filter(([, v]) => v !== '' && v !== null) as [k, v] (k)}
							<div class="flex justify-between gap-3">
								<dt class="text-mute">{k.replaceAll('_', ' ')}</dt>
								<dd class="num text-right break-all text-soft">{typeof v === 'number' && k.includes('cost') ? usd(v, 4) : v}</dd>
							</div>
						{/each}
					</dl>
				</section>
			{/if}
		</aside>
	</div>

	<Dialog open={rejectOpen} title="Reject this mystery?" onclose={() => (rejectOpen = false)}>
		<p>Rejected mysteries are never scheduled. If it is already scheduled it will be removed and the date refilled.</p>
		<label class="label mt-4" for="reject-reason">Reason (kept in the audit log)</label>
		<textarea id="reject-reason" class="field" rows="3" maxlength="500" bind:value={rejectReason}></textarea>
		{#snippet actions()}
			<button class="btn" onclick={() => (rejectOpen = false)}>Cancel</button>
			<button class="btn btn-danger" onclick={reject} disabled={!!busy} data-testid="reject-confirm">Reject</button>
		{/snippet}
	</Dialog>

	<Dialog open={reviseOpen} title="Revise with AI" onclose={() => (reviseOpen = false)}>
		<p>The generation model rewrites this mystery following your instructions. The result is reviewed again and replaces the current text.</p>
		<label class="label mt-4" for="revise-text">What should change?</label>
		<textarea id="revise-text" class="field" rows="4" maxlength="2000" bind:value={reviseText} placeholder="e.g. The second part overlaps with the first; merge them and add the motive as a separate part."></textarea>
		{#snippet actions()}
			<button class="btn" onclick={() => (reviseOpen = false)}>Cancel</button>
			<button class="btn btn-primary" onclick={revise} disabled={!!busy || reviseText.trim().length < 5} data-testid="revise-confirm">Queue revision</button>
		{/snippet}
	</Dialog>
{/if}
