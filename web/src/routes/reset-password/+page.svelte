<script lang="ts">
	import { goto } from '$app/navigation';
	import { onMount } from 'svelte';
	import { api, ApiError } from '#lib/api.ts';
	import AuthCard from '#lib/components/AuthCard.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import TextField from '#lib/components/TextField.svelte';
	import { toasts } from '#lib/toast.svelte.ts';

	// The token arrives in the URL fragment, which browsers never send to a
	// server or include in Referer headers. It is removed from the address bar
	// as soon as it has been read.
	let token = $state('');
	let password = $state('');
	let error = $state('');
	let fieldError = $state('');
	let busy = $state(false);
	let ready = $state(false);

	onMount(() => {
		token = new URLSearchParams(location.hash.slice(1)).get('token') ?? '';
		if (location.hash) history.replaceState(history.state, '', location.pathname);
		ready = true;
	});

	async function submit(e: Event) {
		e.preventDefault();
		if (busy) return;
		busy = true;
		error = '';
		fieldError = '';
		try {
			await api.post('/auth/password-reset/confirm', { token, new_password: password });
			toasts.show('Password changed. Sign in with your new password.', 'good');
			await goto('/login', { replace: true });
		} catch (err) {
			if (err instanceof ApiError) {
				if (err.fields.new_password) fieldError = err.fields.new_password;
				else error = err.message;
			} else {
				error = 'Could not change the password. Please try again.';
			}
		} finally {
			busy = false;
		}
	}
</script>

<svelte:head>
	<title>Choose a new password — WhatTheClue</title>
	<meta name="robots" content="noindex" />
	<meta name="referrer" content="no-referrer" />
</svelte:head>

<AuthCard eyebrow="Almost there" title="Choose a new password">
	{#if ready && !token}
		<Notice tone="bad">This link is incomplete or has already been used.</Notice>
		<a class="btn mt-5 w-full" href="/forgot-password">Request a new link</a>
	{:else}
		<form class="space-y-4" onsubmit={submit} data-testid="reset-form">
			{#if error}
				<Notice tone="bad">{error} <a class="link" href="/forgot-password">Request a new link</a></Notice>
			{/if}
			<TextField id="new-password" label="New password" type="password" bind:value={password} error={fieldError} help="At least 10 characters. You'll be signed out on all devices." autocomplete="new-password" required minlength={10} maxlength={128} />
			<button class="btn btn-primary w-full" disabled={busy}>
				{#if busy}<span class="spinner"></span>{/if} Change password
			</button>
		</form>
	{/if}
</AuthCard>
