<script lang="ts">
	import type { Snippet } from 'svelte';

	interface Props {
		eyebrow: string;
		title: string;
		children: Snippet;
		footer?: Snippet;
	}
	let { eyebrow, title, children, footer }: Props = $props();
</script>

<div class="mx-auto max-w-md">
	<div class="card p-6 sm:p-8">
		<p class="eyebrow">{eyebrow}</p>
		<h1 class="mt-2 text-3xl">{title}</h1>
		<div class="mt-5">{@render children()}</div>
	</div>
	{#if footer}
		<div class="mt-5 text-center text-sm text-soft">{@render footer()}</div>
	{/if}
</div>
