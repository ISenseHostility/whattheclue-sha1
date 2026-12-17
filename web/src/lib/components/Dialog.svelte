<script lang="ts">
	import type { Snippet } from 'svelte';

	interface Props {
		open: boolean;
		title: string;
		onclose: () => void;
		children: Snippet;
		actions?: Snippet;
		wide?: boolean;
	}
	let { open, title, onclose, children, actions, wide = false }: Props = $props();
	let el = $state<HTMLDialogElement | null>(null);
	const id = 'dlg-' + Math.random().toString(36).slice(2, 8);

	$effect(() => {
		if (!el) return;
		if (open && !el.open) el.showModal();
		if (!open && el.open) el.close();
	});

	function backdrop(e: MouseEvent) {
		if (e.target === el) onclose();
	}
</script>

<dialog
	bind:this={el}
	aria-labelledby={id}
	class="dialog {wide ? 'max-w-2xl' : 'max-w-md'}"
	onclose={onclose}
	onclick={backdrop}
>
	<div class="p-6 sm:p-7">
		<h2 {id} class="text-xl text-ink">{title}</h2>
		<div class="mt-3 text-soft">
			{@render children()}
		</div>
		{#if actions}
			<div class="mt-6 flex flex-col-reverse gap-2.5 sm:flex-row sm:justify-end">
				{@render actions()}
			</div>
		{/if}
	</div>
</dialog>

<style>
	.dialog {
		width: calc(100% - 2rem);
		margin: auto;
		padding: 0;
		border: 1px solid var(--line-strong);
		border-radius: 16px;
		background: var(--surface);
		color: var(--ink);
		box-shadow: 0 30px 80px -20px rgba(0, 0, 0, 0.7);
	}
	.dialog::backdrop {
		background: rgba(8, 7, 6, 0.66);
		backdrop-filter: blur(3px);
	}
	.dialog[open] {
		animation: pop-in 0.22s cubic-bezier(0.2, 0.7, 0.2, 1) both;
	}
</style>
