<script lang="ts">
	import Game from '#lib/components/Game.svelte';
</script>

<svelte:head>
	<title>WhatTheClue — today's mystery</title>
</svelte:head>

<div class="mx-auto max-w-3xl">
	<Game target="today" />
</div>
