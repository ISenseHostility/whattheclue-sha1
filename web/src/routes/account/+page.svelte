<script lang="ts">
	import { goto } from '$app/navigation';
	import { api, ApiError } from '#lib/api.ts';
	import Dialog from '#lib/components/Dialog.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import TextField from '#lib/components/TextField.svelte';
	import { shortDate } from '#lib/format.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import type { Me } from '#lib/types.ts';

	let current = $state('');
	let next = $state('');
	let pwFields = $state<Record<string, string>>({});
	let pwError = $state('');
	let pwBusy = $state(false);

	let deleteOpen = $state(false);
	let deletePassword = $state('');
	let deleteError = $state('');
	let deleteBusy = $state(false);

	let resendBusy = $state(false);
	let signingOut = $state(false);

	async function changePassword(e: Event) {
		e.preventDefault();
		if (pwBusy) return;
		pwBusy = true;
		pwFields = {};
		pwError = '';
		try {
			const me = await api.post<Me>('/auth/password', { current_password: current, new_password: next });
			session.apply(me);
			current = '';
			next = '';
			toasts.show('Password changed. Other devices have been signed out.', 'good');
		} catch (err) {
			if (err instanceof ApiError) {
				pwFields = err.fields;
				if (!Object.keys(err.fields).length) pwError = err.message;
			} else pwError = 'Could not change the password.';
		} finally {
			pwBusy = false;
		}
	}

	async function signOut() {
		if (signingOut) return;
		signingOut = true;
		try {
			await api.post('/auth/logout');
			await session.reload();
			toasts.show('Signed out.', 'info');
			await goto('/');
		} catch (err) {
			toasts.show(err instanceof ApiError ? err.message : 'Could not sign out.', 'bad');
		} finally {
			signingOut = false;
		}
	}

	async function resend() {
		if (resendBusy) return;
		resendBusy = true;
		try {
			await api.post('/auth/verify-email/resend');
			toasts.show('Verification email sent. Check your inbox.', 'good');
		} catch (err) {
			toasts.show(err instanceof ApiError ? err.message : 'Could not send the email.', 'bad');
		} finally {
			resendBusy = false;
		}
	}

	async function deleteAccount(e: Event) {
		e.preventDefault();
		if (deleteBusy) return;
		deleteBusy = true;
		deleteError = '';
		try {
			await api.del('/account', { password: deletePassword });
			deleteOpen = false;
			await session.reload();
			toasts.show('Your account and all of its data have been deleted.', 'info', 6000);
			await goto('/');
		} catch (err) {
			deleteError = err instanceof ApiError ? err.message : 'Could not delete the account.';
		} finally {
			deleteBusy = false;
		}
	}
</script>

<svelte:head>
	<title>Account — WhatTheClue</title>
</svelte:head>

<div class="mx-auto max-w-2xl">
	<p class="eyebrow">Your file</p>
	<h1 class="mt-2 text-4xl">Account</h1>

	{#if !session.signedIn}
		<div class="card mt-6 p-6 sm:p-8" data-testid="guest-account">
			<h2 class="text-xl">You're playing as a guest</h2>
			<p class="mt-2 text-soft">
				Your progress is remembered in this browser. With a free account your history, statistics and streak follow you to every device — and what you've done so far comes along.
			</p>
			<div class="mt-5 flex flex-wrap gap-2.5">
				{#if session.config?.registration_enabled}
					<a class="btn btn-primary" href="/register">Create an account</a>
				{/if}
				<a class="btn" href="/login">Sign in</a>
			</div>
		</div>
	{:else if session.me}
		<section class="card mt-6 p-6 sm:p-8" aria-labelledby="profile-heading">
			<h2 id="profile-heading" class="text-xl">Profile</h2>
			<dl class="mt-4 grid gap-4 sm:grid-cols-2">
				<div>
					<dt class="eyebrow">Username</dt>
					<dd class="mt-1 text-lg text-ink" data-testid="account-username">{session.me.username}</dd>
				</div>
				<div>
					<dt class="eyebrow">Email</dt>
					<dd class="mt-1 break-all text-ink">{session.me.email}</dd>
					<dd class="mt-1">
						{#if session.me.email_verified}
							<span class="tag tag-green">Verified</span>
						{:else if session.config?.email_enabled}
							<span class="tag tag-amber">Not verified</span>
							<button class="link ml-2 text-sm" onclick={resend} disabled={resendBusy}>Send verification email</button>
						{/if}
					</dd>
				</div>
				<div>
					<dt class="eyebrow">Member since</dt>
					<dd class="mt-1 text-ink">{session.me.member_since ? shortDate(session.me.member_since) : '—'}</dd>
				</div>
				{#if session.me.admin}
					<div>
						<dt class="eyebrow">Role</dt>
						<dd class="mt-1"><a class="link" href="/admin">Administrator</a></dd>
					</div>
				{/if}
			</dl>
			{#if session.config?.email_verification_required && !session.me.email_verified}
				<Notice tone="warn" class="mt-5">Verify your email address to appear on leaderboards.</Notice>
			{/if}
			<div class="mt-6 flex flex-wrap gap-2.5">
				<a class="btn btn-sm" href="/stats">View statistics</a>
				<button class="btn btn-sm" onclick={signOut} disabled={signingOut} data-testid="logout">Sign out</button>
			</div>
		</section>

		<section class="card mt-4 p-6 sm:p-8" aria-labelledby="password-heading">
			<h2 id="password-heading" class="text-xl">Change password</h2>
			<form class="mt-4 space-y-4" onsubmit={changePassword} data-testid="password-form">
				{#if pwError}<Notice tone="bad">{pwError}</Notice>{/if}
				<TextField id="current-password" label="Current password" type="password" bind:value={current} error={pwFields.current_password} autocomplete="current-password" required maxlength={128} />
				<TextField id="new-password" label="New password" type="password" bind:value={next} error={pwFields.new_password} help="At least 10 characters. Other devices will be signed out." autocomplete="new-password" required minlength={10} maxlength={128} />
				<button class="btn" disabled={pwBusy}>
					{#if pwBusy}<span class="spinner"></span>{/if} Change password
				</button>
			</form>
		</section>

		<section class="card mt-4 border-red/40 p-6 sm:p-8" aria-labelledby="delete-heading">
			<h2 id="delete-heading" class="text-xl">Delete account</h2>
			<p class="mt-2 text-soft">
				Permanently removes your account together with your history, statistics, streak and leaderboard entries. This cannot be undone.
			</p>
			<button class="btn btn-danger mt-4" onclick={() => (deleteOpen = true)} data-testid="delete-account">Delete my account</button>
		</section>

		<Dialog open={deleteOpen} title="Delete your account?" onclose={() => (deleteOpen = false)}>
			<form onsubmit={deleteAccount} id="delete-form" class="space-y-4">
				<p>Everything tied to <strong class="text-ink">{session.me.username}</strong> will be erased immediately. Enter your password to confirm.</p>
				<TextField id="delete-password" label="Password" type="password" bind:value={deletePassword} error={deleteError} autocomplete="current-password" required maxlength={128} />
			</form>
			{#snippet actions()}
				<button class="btn" type="button" onclick={() => (deleteOpen = false)}>Cancel</button>
				<button class="btn btn-danger" form="delete-form" disabled={deleteBusy} data-testid="delete-confirm">
					{#if deleteBusy}<span class="spinner"></span>{/if} Delete forever
				</button>
			{/snippet}
		</Dialog>
	{/if}
</div>
