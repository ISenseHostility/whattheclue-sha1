<script lang="ts">
	interface Props {
		size?: number;
		wordmark?: boolean;
	}
	let { size = 30, wordmark = true }: Props = $props();
</script>

<span class="inline-flex items-center gap-2.5">
	<svg width={size} height={size} viewBox="0 0 64 64" aria-hidden="true" focusable="false">
		<rect x="2" y="2" width="60" height="60" rx="14" fill="#181714" stroke="#e2ab4b" stroke-width="2.5" />
		<g transform="translate(32 32.5) scale(1.2) translate(-32.5 -32.5)"><path
			d="M21.5 25.500C21.5 18.5 26.5 14 32.8 14 39 14 43.5 18 43.5 23.6 43.5 28 41 30.6 37.8 32.9 35 34.9 34.2 36.2 34.2 39.500H28.200C28.2 34.5 29.5 32.2 33 29.7 35.6 27.8 37 26.3 37 23.9 37 21.4 35.3 19.7 32.6 19.7 29.7 19.7 27.8 21.8 27.7 25.500Z"
			fill="#e2ab4b"
		/>
		<rect x="27.4" y="43.5" width="7.6" height="7.6" rx="1.2" fill="#7fc98d" /></g>
	</svg>
	{#if wordmark}
		<span class="font-serif text-[1.3rem] font-semibold tracking-tight text-ink"
			>What<span class="text-mute italic font-normal">The</span><span class="text-amber">Clue</span></span
		>
	{/if}
</span>
