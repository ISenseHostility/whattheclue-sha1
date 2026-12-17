<script lang="ts">
	import { page } from '$app/state';
	import { session } from '#lib/session.svelte.ts';
	import { theme } from '#lib/theme.svelte.ts';
	import Icon from './Icon.svelte';
	import Logo from './Logo.svelte';

	let menuOpen = $state(false);
	let menu = $state<HTMLDialogElement | null>(null);

	const links = [
		{ href: '/', label: 'Today' },
		{ href: '/archive', label: 'Archive' },
		{ href: '/leaderboard', label: 'Leaderboard' },
		{ href: '/stats', label: 'Statistics' },
		{ href: '/how-to-play', label: 'How to play' }
	];

	const path = $derived(page.url.pathname);
	const active = (href: string) => (href === '/' ? path === '/' : path === href || path.startsWith(href + '/'));
	const env = $derived(session.config?.environment ?? '');
	const envLabel = $derived(env === 'staging' ? 'Staging' : env === 'development' ? 'Dev' : env === 'test' ? 'Test' : '');

	$effect(() => {
		if (!menu) return;
		if (menuOpen && !menu.open) menu.showModal();
		if (!menuOpen && menu.open) menu.close();
	});
	$effect(() => {
		// Close the menu after navigating.
		void path;
		menuOpen = false;
	});
</script>

<a href="#main" class="skip-link">Skip to content</a>

<header class="sticky top-0 z-30 border-b border-line bg-bg/85 backdrop-blur-md">
	<div class="mx-auto flex h-[60px] max-w-5xl items-center gap-3 px-4 sm:px-6">
		<a href="/" class="flex shrink-0 items-center rounded-lg no-underline" aria-label="WhatTheClue — today's mystery">
			<Logo />
		</a>
		{#if envLabel}
			<span class="tag tag-amber hidden min-[380px]:inline-flex" data-testid="env-indicator" title="This is not the production site">{envLabel}</span>
		{/if}

		<nav class="ml-auto hidden items-center gap-0.5 lg:flex" aria-label="Main">
			{#each links as l (l.href)}
				<a
					href={l.href}
					class="rounded-lg px-3 py-2 text-[0.9375rem] whitespace-nowrap no-underline transition-colors
					{active(l.href) ? 'bg-raised text-ink' : 'text-soft hover:text-ink'}"
					aria-current={active(l.href) ? 'page' : undefined}>{l.label}</a
				>
			{/each}
		</nav>

		<div class="ml-auto flex items-center gap-1 lg:ml-2">
			<button
				class="btn btn-ghost btn-sm !px-2.5"
				onclick={() => theme.toggle()}
				aria-label={theme.value === 'dark' ? 'Switch to light theme' : 'Switch to dark theme'}
				data-testid="theme-toggle"
			>
				<Icon name={theme.value === 'dark' ? 'sun' : 'moon'} />
			</button>
			{#if session.signedIn}
				<a class="btn btn-sm hidden max-w-[11rem] sm:inline-flex" href="/account" data-testid="account-link">
					<Icon name="user" size={16} />
					<span class="truncate">{session.me?.username}</span>
				</a>
			{:else}
				<a class="btn btn-sm hidden sm:inline-flex" href="/login" data-testid="login-link">Sign in</a>
			{/if}
			<button class="btn btn-ghost btn-sm !px-2.5 lg:hidden" onclick={() => (menuOpen = true)} aria-label="Open menu" aria-haspopup="dialog" data-testid="menu-button">
				<Icon name="menu" />
			</button>
		</div>
	</div>
</header>

<dialog bind:this={menu} class="menu" aria-label="Menu" onclose={() => (menuOpen = false)} onclick={(e) => e.target === menu && (menuOpen = false)}>
	<div class="flex items-center justify-between border-b border-line px-4 py-3">
		<Logo />
		<button class="btn btn-ghost btn-sm !px-2.5" onclick={() => (menuOpen = false)} aria-label="Close menu">
			<Icon name="close" />
		</button>
	</div>
	<nav class="flex flex-col p-3" aria-label="Main">
		{#each links as l (l.href)}
			<a
				href={l.href}
				class="rounded-xl px-4 py-3.5 font-serif text-xl no-underline {active(l.href) ? 'bg-raised text-amber' : 'text-ink'}"
				aria-current={active(l.href) ? 'page' : undefined}>{l.label}</a
			>
		{/each}
		<div class="my-2 border-t border-line"></div>
		{#if session.signedIn}
			<a href="/account" class="rounded-xl px-4 py-3.5 text-ink no-underline">
				Account <span class="text-mute">· {session.me?.username}</span>
			</a>
			{#if session.admin}
				<a href="/admin" class="rounded-xl px-4 py-3.5 text-ink no-underline">Administration</a>
			{/if}
		{:else}
			<a href="/login" class="rounded-xl px-4 py-3.5 text-ink no-underline">Sign in</a>
			{#if session.config?.registration_enabled}
				<a href="/register" class="rounded-xl px-4 py-3.5 text-ink no-underline">Create account</a>
			{/if}
		{/if}
	</nav>
</dialog>

<style>
	.skip-link {
		position: absolute;
		left: 0.75rem;
		top: -4rem;
		z-index: 60;
		padding: 0.6rem 1rem;
		border-radius: 10px;
		background: var(--amber);
		color: var(--on-amber);
		font-weight: 600;
		text-decoration: none;
	}
	.skip-link:focus {
		top: 0.75rem;
	}
	.menu {
		width: min(22rem, 100%);
		max-width: 100%;
		height: 100dvh;
		max-height: 100dvh;
		margin: 0 0 0 auto;
		padding: 0;
		border: 0;
		border-left: 1px solid var(--line-strong);
		background: var(--surface);
		color: var(--ink);
	}
	.menu::backdrop {
		background: rgba(8, 7, 6, 0.66);
		backdrop-filter: blur(3px);
	}
</style>
