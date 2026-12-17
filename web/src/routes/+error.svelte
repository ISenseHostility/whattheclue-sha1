<script lang="ts">
	import { page } from '$app/state';
</script>

<svelte:head>
	<title>Not found — WhatTheClue</title>
	<meta name="robots" content="noindex" />
</svelte:head>

<div class="card mx-auto max-w-xl p-8 text-center sm:p-12">
	<p class="eyebrow">Error {page.status}</p>
	<h1 class="mt-3 text-3xl">{page.status === 404 ? 'This trail has gone cold' : 'Something went wrong'}</h1>
	<p class="mt-3 text-soft">
		{page.status === 404 ? "There's nothing at this address. The mystery you're looking for is elsewhere." : 'Please try again in a moment.'}
	</p>
	<a class="btn btn-primary mt-6" href="/">Today's mystery</a>
</div>
