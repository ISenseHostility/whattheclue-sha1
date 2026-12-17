<script lang="ts">
	import type { Snippet } from 'svelte';
	import Icon from './Icon.svelte';

	interface Props {
		tone?: 'info' | 'good' | 'warn' | 'bad';
		children: Snippet;
		class?: string;
	}
	let { tone = 'info', children, class: cls = '' }: Props = $props();
</script>

<div
	class="flex items-start gap-3 rounded-xl border px-4 py-3 text-[0.9375rem] {cls}
	{tone === 'good'
		? 'border-green/50 bg-green-soft text-ink'
		: tone === 'warn'
			? 'border-amber/50 bg-amber-soft text-ink'
			: tone === 'bad'
				? 'border-red/50 bg-red-soft text-ink'
				: 'border-line-strong bg-raised text-soft'}"
	role={tone === 'bad' ? 'alert' : 'status'}
>
	<span class="mt-0.5 shrink-0 {tone === 'good' ? 'text-green' : tone === 'warn' ? 'text-amber' : tone === 'bad' ? 'text-red' : 'text-mute'}">
		<Icon name={tone === 'good' ? 'check' : tone === 'info' ? 'info' : 'alert'} size={18} />
	</span>
	<div class="min-w-0 flex-1">{@render children()}</div>
</div>
