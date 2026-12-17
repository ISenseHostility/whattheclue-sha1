<script lang="ts">
	import { onMount } from 'svelte';
	import { api, ApiError } from '#lib/api.ts';
	import AuthCard from '#lib/components/AuthCard.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import { session } from '#lib/session.svelte.ts';

	let phase = $state<'working' | 'done' | 'failed'>('working');
	let message = $state('');

	onMount(async () => {
		const token = new URLSearchParams(location.hash.slice(1)).get('token') ?? '';
		if (location.hash) history.replaceState(history.state, '', location.pathname);
		if (!token) {
			phase = 'failed';
			message = 'This link is incomplete or has already been used.';
			return;
		}
		try {
			await api.post('/auth/verify-email', { token });
			await session.reload();
			phase = 'done';
		} catch (err) {
			phase = 'failed';
			message = err instanceof ApiError ? err.message : 'Could not verify the address. Please try again.';
		}
	});
</script>

<svelte:head>
	<title>Verify email — WhatTheClue</title>
	<meta name="robots" content="noindex" />
	<meta name="referrer" content="no-referrer" />
</svelte:head>

<AuthCard eyebrow="Email" title="Verify your address">
	{#if phase === 'working'}
		<p class="flex items-center gap-3 text-soft"><span class="spinner text-amber"></span> Checking your link…</p>
	{:else if phase === 'done'}
		<Notice tone="good">Your email address is verified. Thank you.</Notice>
		<a class="btn btn-primary mt-5 w-full" href="/">Play today's mystery</a>
	{:else}
		<Notice tone="bad">{message}</Notice>
		<a class="btn mt-5 w-full" href="/account">Open your account</a>
	{/if}
</AuthCard>
