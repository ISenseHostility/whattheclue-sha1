<script lang="ts">
	import type { HTMLInputAttributes } from 'svelte/elements';

	interface Props extends HTMLInputAttributes {
		label: string;
		id: string;
		value: string;
		error?: string;
		help?: string;
	}
	let { label, id, value = $bindable(), error = '', help = '', ...rest }: Props = $props();
</script>

<div>
	<label class="label" for={id}>{label}</label>
	<input
		{id}
		class="field"
		bind:value
		aria-invalid={error ? 'true' : undefined}
		aria-describedby={error || help ? `${id}-msg` : undefined}
		{...rest}
	/>
	{#if error || help}
		<p id="{id}-msg" class="mt-1.5 text-[0.8125rem] {error ? 'text-red' : 'text-mute'}">{error || help}</p>
	{/if}
</div>
