<script lang="ts">
	import { api, ApiError } from '#lib/api.ts';
	import Dialog from '#lib/components/Dialog.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import { toasts } from '#lib/toast.svelte.ts';
	import { CATEGORIES } from './types.ts';

	interface Props {
		open: boolean;
		onclose: () => void;
		ondone?: () => void;
	}
	let { open, onclose, ondone }: Props = $props();

	let category = $state('');
	let instructions = $state('');
	let count = $state(1);
	let busy = $state(false);
	let error = $state('');

	async function submit(e: Event) {
		e.preventDefault();
		if (busy) return;
		busy = true;
		error = '';
		try {
			await api.post('/admin/generate', { category, instructions, count });
			toasts.show(count === 1 ? 'Generation job queued.' : `${count} generation jobs queued.`, 'good');
			instructions = '';
			onclose();
			ondone?.();
		} catch (err) {
			error = err instanceof ApiError ? err.message : 'Could not queue the job.';
		} finally {
			busy = false;
		}
	}
</script>

<Dialog {open} title="Generate mysteries" {onclose}>
	<form id="generate-form" class="space-y-4" onsubmit={submit}>
		<p class="text-sm">
			Each job drafts a mystery, has it solved blind and reviewed by separate requests, and repairs or rejects it. Results appear in the review queue.
		</p>
		{#if error}<Notice tone="bad">{error}</Notice>{/if}
		<div>
			<label class="label" for="gen-category">Category</label>
			<select id="gen-category" class="field" bind:value={category}>
				<option value="">Automatic (keeps the mix varied)</option>
				{#each Object.entries(CATEGORIES) as [value, label] (value)}
					<option {value}>{label}</option>
				{/each}
			</select>
		</div>
		<div>
			<label class="label" for="gen-count">How many</label>
			<select id="gen-count" class="field" bind:value={count}>
				{#each [1, 2, 3, 4, 5] as n (n)}<option value={n}>{n}</option>{/each}
			</select>
		</div>
		<div>
			<label class="label" for="gen-instructions">Editor instructions (optional)</label>
			<textarea id="gen-instructions" class="field" rows="3" maxlength="2000" bind:value={instructions} placeholder="e.g. Set it in a lighthouse; keep it suitable for all ages."></textarea>
		</div>
	</form>
	{#snippet actions()}
		<button class="btn" type="button" onclick={onclose}>Cancel</button>
		<button class="btn btn-primary" form="generate-form" disabled={busy} data-testid="generate-submit">
			{#if busy}<span class="spinner"></span>{/if} Queue generation
		</button>
	{/snippet}
</Dialog>
