<script lang="ts">
	import Icon from './Icon.svelte';

	interface Props {
		page: number;
		pages: number;
		onpage: (p: number) => void;
		label?: string;
		prev?: string;
		next?: string;
	}
	let { page, pages, onpage, label = "Pagination", prev = "Previous", next = "Next" }: Props = $props();
</script>

{#if pages > 1}
	<nav class="mt-6 flex items-center justify-between gap-3" aria-label={label}>
		<button class="btn btn-sm" disabled={page <= 1} onclick={() => onpage(page - 1)}>
			<Icon name="arrow-left" size={16} /> {prev}
		</button>
		<span class="num text-sm text-mute" aria-current="page">Page {page} of {pages}</span>
		<button class="btn btn-sm" disabled={page >= pages} onclick={() => onpage(page + 1)}>
			{next} <Icon name="arrow-right" size={16} />
		</button>
	</nav>
{/if}
