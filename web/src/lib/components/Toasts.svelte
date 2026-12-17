<script lang="ts">
	import { toasts } from '#lib/toast.svelte.ts';
</script>

<div class="pointer-events-none fixed inset-x-0 bottom-4 z-50 flex flex-col items-center gap-2 px-4" aria-live="polite">
	{#each toasts.items as t (t.id)}
		<div
			class="animate-pop pointer-events-auto rounded-xl border px-4 py-2.5 text-sm font-medium shadow-lg
			{t.tone === 'good'
				? 'border-green bg-surface text-green'
				: t.tone === 'bad'
					? 'border-red bg-surface text-red'
					: 'border-line-strong bg-surface text-ink'}"
			role="status"
		>
			{t.text}
		</div>
	{/each}
</div>
