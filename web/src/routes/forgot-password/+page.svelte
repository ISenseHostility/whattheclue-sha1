<script lang="ts">
	import { api, ApiError } from '#lib/api.ts';
	import AuthCard from '#lib/components/AuthCard.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import TextField from '#lib/components/TextField.svelte';
	import { session } from '#lib/session.svelte.ts';

	let email = $state('');
	let error = $state('');
	let sent = $state(false);
	let busy = $state(false);

	async function submit(e: Event) {
		e.preventDefault();
		if (busy) return;
		busy = true;
		error = '';
		try {
			await api.post('/auth/password-reset/request', { email });
			sent = true;
		} catch (err) {
			error = err instanceof ApiError ? err.message : 'Could not send the request. Please try again.';
		} finally {
			busy = false;
		}
	}
</script>

<svelte:head>
	<title>Reset password — WhatTheClue</title>
</svelte:head>

<AuthCard eyebrow="Lost the key?" title="Reset your password">
	{#if session.config && !session.config.email_enabled}
		<Notice tone="warn">
			Password reset by email isn't available on this server. Please contact the site operator.
		</Notice>
	{:else if sent}
		<Notice tone="good">
			If an account exists for that address, we've sent a link to reset the password. It is valid for one hour. Check your spam folder if it doesn't arrive.
		</Notice>
		<a class="btn mt-5 w-full" href="/login">Back to sign in</a>
	{:else}
		<form class="space-y-4" onsubmit={submit} data-testid="forgot-form">
			<p class="text-sm text-soft">Enter the email address of your account and we'll send you a reset link.</p>
			{#if error}<Notice tone="bad">{error}</Notice>{/if}
			<TextField id="email" label="Email" type="email" bind:value={email} autocomplete="email" required maxlength={254} />
			<button class="btn btn-primary w-full" disabled={busy}>
				{#if busy}<span class="spinner"></span>{/if} Send reset link
			</button>
		</form>
	{/if}
	{#snippet footer()}
		<a class="link" href="/login">Back to sign in</a>
	{/snippet}
</AuthCard>
