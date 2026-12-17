<script lang="ts">
	import '../app.css';
	import { onMount } from 'svelte';
	import Footer from '#lib/components/Footer.svelte';
	import Header from '#lib/components/Header.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import Logo from '#lib/components/Logo.svelte';
	import Toasts from '#lib/components/Toasts.svelte';
	import { session } from '#lib/session.svelte.ts';
	import type { LayoutProps } from './$types';

	let { children }: LayoutProps = $props();

	onMount(() => {
		void session.boot();
	});
</script>

{#if session.ready}
	<Header />
	<main id="main" tabindex="-1" class="mx-auto w-full max-w-5xl px-4 pt-6 outline-none sm:px-6 sm:pt-10">
		{@render children()}
	</main>
	<Footer />
{:else if session.error}
	<div class="mx-auto flex min-h-dvh max-w-md flex-col items-center justify-center px-6 text-center">
		<Logo size={44} />
		<h1 class="mt-8 text-2xl">We can't reach WhatTheClue right now</h1>
		<p class="mt-3 text-soft">{session.error}</p>
		<button class="btn btn-primary mt-6" onclick={() => session.boot()}>
			<Icon name="refresh" size={18} /> Try again
		</button>
	</div>
{:else}
	<div class="flex min-h-dvh items-center justify-center" aria-busy="true" aria-label="Loading WhatTheClue">
		<div class="animate-pulse"><Logo size={44} wordmark={false} /></div>
	</div>
{/if}
<Toasts />
