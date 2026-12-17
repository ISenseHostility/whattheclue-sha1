<script lang="ts">
	import Notice from '#lib/components/Notice.svelte';
	import { CATEGORIES, type Fragment } from './types.ts';

	export interface Draft {
		title: string;
		category: string;
		difficulty: number;
		story: string;
		question: string;
		premise_summary: string;
		fragments: Fragment[];
	}

	interface Props {
		draft: Draft;
		issues?: string[];
		busy?: boolean;
		submitLabel: string;
		onsubmit: (d: Draft) => void;
		oncancel?: () => void;
	}
	let { draft = $bindable(), issues = [], busy = false, submitLabel, onsubmit, oncancel }: Props = $props();

	let problems = $state<HTMLDivElement | null>(null);

	// The save button is at the bottom of a long form; bring the list of
	// problems into view when the server sends one back.
	$effect(() => {
		if (issues.length && problems) {
			problems.scrollIntoView({ block: 'center', behavior: 'auto' });
			problems.focus({ preventScroll: true });
		}
	});

	const lines = (v: string) =>
		v
			.split('\n')
			.map((s) => s.trim())
			.filter(Boolean);

	function addFragment() {
		draft.fragments = [...draft.fragments, { body: '', required_facts: [], optional_facts: [], criteria: '' }];
	}
	function removeFragment(i: number) {
		draft.fragments = draft.fragments.filter((_, n) => n !== i);
	}
	function move(i: number, by: number) {
		const next = [...draft.fragments];
		const j = i + by;
		if (j < 0 || j >= next.length) return;
		[next[i], next[j]] = [next[j], next[i]];
		draft.fragments = next;
	}
</script>

<form
	class="space-y-5"
	onsubmit={(e) => {
		e.preventDefault();
		onsubmit(draft);
	}}
	data-testid="mystery-form"
>
	{#if issues.length}
		<div bind:this={problems} tabindex="-1" class="rounded-xl" data-testid="mystery-issues">
			<Notice tone="bad">
				<p class="font-medium">Please fix the following:</p>
				<ul class="mt-1 list-disc pl-5">
					{#each issues as issue (issue)}<li>{issue}</li>{/each}
				</ul>
			</Notice>
		</div>
	{/if}

	<div class="grid gap-4 sm:grid-cols-[1fr_12rem_8rem]">
		<div>
			<label class="label" for="m-title">Title</label>
			<input id="m-title" class="field" bind:value={draft.title} maxlength="80" required />
		</div>
		<div>
			<label class="label" for="m-category">Category</label>
			<select id="m-category" class="field" bind:value={draft.category} required>
				{#each Object.entries(CATEGORIES) as [value, label] (value)}<option {value}>{label}</option>{/each}
			</select>
		</div>
		<div>
			<label class="label" for="m-difficulty">Difficulty</label>
			<select id="m-difficulty" class="field" bind:value={draft.difficulty}>
				{#each [1, 2, 3, 4, 5] as n (n)}<option value={n}>{n}</option>{/each}
			</select>
		</div>
	</div>
	<div>
		<label class="label" for="m-story">Story (what the player sees)</label>
		<textarea id="m-story" class="field font-serif" rows="4" bind:value={draft.story} required></textarea>
	</div>
	<div>
		<label class="label" for="m-question">Question</label>
		<input id="m-question" class="field" bind:value={draft.question} maxlength="200" required />
	</div>
	<div>
		<label class="label" for="m-premise">Premise summary (internal, used to avoid repeats)</label>
		<textarea id="m-premise" class="field" rows="2" bind:value={draft.premise_summary} required></textarea>
	</div>

	<fieldset>
		<legend class="text-lg font-serif text-ink">Hidden solution — {draft.fragments.length} parts (3–6)</legend>
		<div class="mt-3 space-y-4">
			{#each draft.fragments as f, i (i)}
				<div class="rounded-xl border border-line-strong p-4">
					<div class="flex items-center justify-between gap-2">
						<p class="eyebrow">Part {i + 1}</p>
						<div class="flex gap-1">
							<button type="button" class="btn btn-ghost btn-sm" onclick={() => move(i, -1)} disabled={i === 0} aria-label="Move part {i + 1} up">↑</button>
							<button type="button" class="btn btn-ghost btn-sm" onclick={() => move(i, 1)} disabled={i === draft.fragments.length - 1} aria-label="Move part {i + 1} down">↓</button>
							<button type="button" class="btn btn-ghost btn-sm text-red" onclick={() => removeFragment(i)} aria-label="Remove part {i + 1}">Remove</button>
						</div>
					</div>
					<label class="label mt-2" for="f-body-{i}">Text revealed to the player</label>
					<textarea id="f-body-{i}" class="field font-serif" rows="3" bind:value={f.body} required></textarea>
					<div class="mt-3 grid gap-3 sm:grid-cols-2">
						<div>
							<label class="label" for="f-req-{i}">Required facts (one per line)</label>
							<textarea id="f-req-{i}" class="field text-sm" rows="3" value={f.required_facts.join('\n')} oninput={(e) => (f.required_facts = lines(e.currentTarget.value))} required></textarea>
						</div>
						<div>
							<label class="label" for="f-opt-{i}">Optional details (one per line)</label>
							<textarea id="f-opt-{i}" class="field text-sm" rows="3" value={f.optional_facts.join('\n')} oninput={(e) => (f.optional_facts = lines(e.currentTarget.value))}></textarea>
						</div>
					</div>
					<label class="label mt-3" for="f-crit-{i}">Evaluation criteria (when does a guess count?)</label>
					<textarea id="f-crit-{i}" class="field text-sm" rows="2" bind:value={f.criteria} required></textarea>
				</div>
			{/each}
		</div>
		<button type="button" class="btn btn-sm mt-3" onclick={addFragment} disabled={draft.fragments.length >= 6}>Add a part</button>
	</fieldset>

	<div class="flex flex-wrap justify-end gap-2.5 border-t border-line pt-5">
		{#if oncancel}<button type="button" class="btn" onclick={oncancel}>Cancel</button>{/if}
		<button class="btn btn-primary" disabled={busy}>
			{#if busy}<span class="spinner"></span>{/if}
			{submitLabel}
		</button>
	</div>
</form>
