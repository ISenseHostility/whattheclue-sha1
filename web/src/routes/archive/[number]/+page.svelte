<script lang="ts">
	import { page } from '$app/state';
	import Game from '#lib/components/Game.svelte';

	const number = $derived(Number(page.params.number));
	const valid = $derived(Number.isInteger(number) && number > 0 && number < 10_000_000);
</script>

<svelte:head>
	<title>Mystery #{page.params.number} — WhatTheClue</title>
</svelte:head>

<div class="mx-auto max-w-3xl">
	<a class="btn btn-ghost btn-sm mb-4 -ml-2" href="/archive">← Archive</a>
	{#if valid}
		<Game target={number} />
	{:else}
		<div class="card p-8 text-center">
			<h1 class="text-2xl">There is no mystery here</h1>
			<a class="btn btn-primary mt-5" href="/archive">Browse the archive</a>
		</div>
	{/if}
</div>
