<script lang="ts">
	import { goto } from '$app/navigation';
	import { api, ApiError } from '#lib/api.ts';
	import AuthCard from '#lib/components/AuthCard.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import TextField from '#lib/components/TextField.svelte';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import type { Me } from '#lib/types.ts';

	let username = $state('');
	let email = $state('');
	let password = $state('');
	let error = $state('');
	let fields = $state<Record<string, string>>({});
	let busy = $state(false);

	$effect(() => {
		if (session.signedIn && !busy) void goto('/account', { replace: true });
	});

	async function submit(e: Event) {
		e.preventDefault();
		if (busy) return;
		busy = true;
		error = '';
		fields = {};
		try {
			const me = await api.post<Me>('/auth/register', { username, email, password });
			session.apply(me);
			toasts.show(
				session.config?.email_verification_required
					? 'Account created. Check your inbox to verify your email address.'
					: `Account created. Welcome, ${me.username}.`,
				'good'
			);
			await goto('/', { replace: true });
		} catch (err) {
			if (err instanceof ApiError) {
				fields = err.fields;
				if (!Object.keys(err.fields).length) error = err.message;
			} else {
				error = 'Could not create the account. Please try again.';
			}
		} finally {
			busy = false;
		}
	}
</script>

<svelte:head>
	<title>Create account — WhatTheClue</title>
</svelte:head>

<AuthCard eyebrow="Join the agency" title="Create an account">
	{#if session.config && !session.config.registration_enabled}
		<Notice tone="warn">Registration is currently closed. You can still <a class="link" href="/">play as a guest</a>.</Notice>
	{:else}
		<form class="space-y-4" onsubmit={submit} data-testid="register-form">
			<p class="text-sm text-soft">
				Free, and optional. Everything you've done as a guest in this browser — history, statistics, streak — moves into your new account.
			</p>
			{#if error}<Notice tone="bad">{error}</Notice>{/if}
			<TextField id="username" label="Username" bind:value={username} error={fields.username} help="3–20 letters, numbers, hyphens or underscores. Shown on leaderboards." autocomplete="username" autocapitalize="none" spellcheck={false} required minlength={3} maxlength={20} />
			<TextField id="email" label="Email" type="email" bind:value={email} error={fields.email} help="Used only for password resets and account notices." autocomplete="email" required maxlength={254} />
			<TextField id="password" label="Password" type="password" bind:value={password} error={fields.password} help="At least 10 characters." autocomplete="new-password" required minlength={10} maxlength={128} />
			<button class="btn btn-primary w-full" disabled={busy}>
				{#if busy}<span class="spinner"></span>{/if} Create account
			</button>
			<p class="text-center text-xs text-mute">
				By creating an account you agree to the <a class="link" href="/terms">terms</a> and <a class="link" href="/privacy">privacy policy</a>.
			</p>
		</form>
	{/if}
	{#snippet footer()}
		Already have an account? <a class="link" href="/login">Sign in</a>
	{/snippet}
</AuthCard>
