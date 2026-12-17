<script lang="ts">
	interface Props {
		label: string;
		value: string | number;
		sub?: string;
		tone?: 'default' | 'good' | 'warn' | 'bad';
	}
	let { label, value, sub = '', tone = 'default' }: Props = $props();
</script>

<div class="card p-4">
	<p class="eyebrow">{label}</p>
	<p class="num mt-2 text-2xl leading-none {tone === 'good' ? 'text-green' : tone === 'warn' ? 'text-amber' : tone === 'bad' ? 'text-red' : 'text-ink'}">{value}</p>
	{#if sub}<p class="mt-1.5 text-xs text-mute">{sub}</p>{/if}
</div>
