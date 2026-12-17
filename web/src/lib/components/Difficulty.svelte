<script lang="ts">
	import { difficultyLabel } from '#lib/format.ts';
	let { level }: { level: number } = $props();
</script>

<span class="inline-flex items-center gap-1.5" title="Difficulty: {difficultyLabel(level)}">
	<span class="sr-only">Difficulty {level} of 5, {difficultyLabel(level)}</span>
	<span class="flex gap-[3px]" aria-hidden="true">
		{#each [1, 2, 3, 4, 5] as i (i)}
			<span class="h-1.5 w-1.5 rounded-full {i <= level ? 'bg-amber' : 'bg-line-strong'}"></span>
		{/each}
	</span>
</span>
