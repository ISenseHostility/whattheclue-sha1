<script lang="ts">
	import { goto } from '$app/navigation';
	import { api, ApiError } from '#lib/api.ts';
	import AuthCard from '#lib/components/AuthCard.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import TextField from '#lib/components/TextField.svelte';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import type { Me } from '#lib/types.ts';

	let login = $state('');
	let password = $state('');
	let error = $state('');
	let busy = $state(false);

	$effect(() => {
		if (session.signedIn && !busy) void goto('/account', { replace: true });
	});

	async function submit(e: Event) {
		e.preventDefault();
		if (busy) return;
		busy = true;
		error = '';
		try {
			const res = await api.post<{ me: Me; merged_attempts: number }>('/auth/login', { login, password });
			session.apply(res.me);
			toasts.show(
				res.merged_attempts > 0
					? `Welcome back, ${res.me.username}. Your guest progress was added to your account.`
					: `Welcome back, ${res.me.username}.`,
				'good'
			);
			await goto('/', { replace: true });
		} catch (err) {
			error = err instanceof ApiError ? err.message : 'Could not sign in. Please try again.';
			password = '';
		} finally {
			busy = false;
		}
	}
</script>

<svelte:head>
	<title>Sign in — WhatTheClue</title>
</svelte:head>

<AuthCard eyebrow="Welcome back" title="Sign in">
	<form class="space-y-4" onsubmit={submit} data-testid="login-form">
		{#if error}<Notice tone="bad">{error}</Notice>{/if}
		<TextField id="login" label="Username or email" bind:value={login} autocomplete="username" autocapitalize="none" spellcheck={false} required maxlength={254} />
		<TextField id="password" label="Password" type="password" bind:value={password} autocomplete="current-password" required maxlength={128} />
		<button class="btn btn-primary w-full" disabled={busy}>
			{#if busy}<span class="spinner"></span>{/if} Sign in
		</button>
		<p class="text-center text-sm"><a class="link" href="/forgot-password">Forgot your password?</a></p>
	</form>
	{#snippet footer()}
		{#if session.config?.registration_enabled}
			New here? <a class="link" href="/register">Create an account</a> — or just <a class="link" href="/">play as a guest</a>.
		{:else}
			You can always <a class="link" href="/">play as a guest</a>.
		{/if}
	{/snippet}
</AuthCard>
