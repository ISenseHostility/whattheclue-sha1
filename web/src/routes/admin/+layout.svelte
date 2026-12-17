<script lang="ts">
	import { page } from '$app/state';
	import { session } from '#lib/session.svelte.ts';
	import type { LayoutProps } from './$types';

	let { children }: LayoutProps = $props();

	const tabs = [
		{ href: '/admin', label: 'Overview' },
		{ href: '/admin/mysteries', label: 'Mysteries' },
		{ href: '/admin/schedule', label: 'Schedule' },
		{ href: '/admin/ai', label: 'AI & costs' },
		{ href: '/admin/jobs', label: 'Generation jobs' },
		{ href: '/admin/audit', label: 'Audit log' }
	];
	const path = $derived(page.url.pathname);
	const active = (href: string) => (href === '/admin' ? path === '/admin' : path.startsWith(href));
</script>

<svelte:head>
	<meta name="robots" content="noindex, nofollow" />
</svelte:head>

{#if !session.admin}
	<!-- The server enforces the administrator role on every admin API call;
	     this screen only explains why nothing is shown. -->
	<div class="card mx-auto max-w-md p-8 text-center" data-testid="admin-denied">
		<p class="eyebrow">Restricted</p>
		<h1 class="mt-2 text-2xl">Administrators only</h1>
		<p class="mt-2 text-soft">
			{session.signedIn ? "Your account doesn't have access to this area." : 'Sign in with an administrator account to continue.'}
		</p>
		{#if !session.signedIn}<a class="btn btn-primary mt-5" href="/login">Sign in</a>{:else}<a class="btn mt-5" href="/">Back to the game</a>{/if}
	</div>
{:else}
	<div data-testid="admin">
		<p class="eyebrow">Back office</p>
		<nav class="mt-3 -mx-4 flex gap-1 overflow-x-auto border-b border-line px-4 sm:mx-0 sm:px-0" aria-label="Administration">
			{#each tabs as t (t.href)}
				<a
					href={t.href}
					class="-mb-px whitespace-nowrap border-b-2 px-3 py-2.5 text-[0.9375rem] no-underline
					{active(t.href) ? 'border-amber text-ink' : 'border-transparent text-soft hover:text-ink'}"
					aria-current={active(t.href) ? 'page' : undefined}>{t.label}</a
				>
			{/each}
		</nav>
		<div class="mt-6">{@render children()}</div>
	</div>
{/if}
