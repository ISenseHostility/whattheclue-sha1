<script lang="ts">
	import { session } from '#lib/session.svelte.ts';
</script>

<footer class="mt-16 border-t border-line">
	<div class="mx-auto flex max-w-5xl flex-col gap-4 px-4 py-8 text-sm text-mute sm:flex-row sm:items-center sm:justify-between sm:px-6">
		<p class="font-serif text-base italic text-soft">One mystery. Every day. Every guess counts.</p>
		<nav class="flex flex-wrap gap-x-5 gap-y-2" aria-label="Footer">
			<a class="hover:text-ink" href="/how-to-play">How to play</a>
			<a class="hover:text-ink" href="/about">About</a>
			<a class="hover:text-ink" href="/privacy">Privacy</a>
			<a class="hover:text-ink" href="/terms">Terms</a>
			{#if session.admin}<a class="hover:text-ink" href="/admin">Admin</a>{/if}
		</nav>
	</div>
	{#if session.config?.mock_ai}
		<p class="mx-auto max-w-5xl px-4 pb-6 text-xs text-mute sm:px-6" data-testid="mock-notice">
			This environment uses a simulated referee for testing. Verdicts are not produced by the production AI.
		</p>
	{/if}
</footer>
