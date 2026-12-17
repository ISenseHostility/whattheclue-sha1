<script lang="ts" generics="T">
	import type { Snippet } from 'svelte';
	import { untrack } from 'svelte';
	import { api, ApiError } from '#lib/api.ts';
	import Icon from '#lib/components/Icon.svelte';
	import Notice from '#lib/components/Notice.svelte';

	// Loads an admin resource and re-loads it when `path` or `version` changes.
	interface Props {
		path: string;
		version?: number;
		poll?: number;
		children: Snippet<[T]>;
	}
	let { path, version = 0, poll = 0, children }: Props = $props();

	let data = $state<T | null>(null);
	let error = $state('');
	let loading = $state(true);

	async function load(p: string, quiet = false) {
		if (!quiet) loading = true;
		try {
			data = await api.get<T>(p);
			error = '';
		} catch (err) {
			if (!quiet || !data) error = err instanceof ApiError ? err.message : 'Could not load this page.';
		} finally {
			loading = false;
		}
	}

	$effect(() => {
		const p = path;
		void version;
		untrack(() => void load(p, data !== null));
		if (!poll) return;
		const timer = setInterval(() => void load(p, true), poll);
		return () => clearInterval(timer);
	});
</script>

{#if error}
	<Notice tone="bad">
		{error}
		<button class="link ml-2" onclick={() => load(path)}><Icon name="refresh" size={14} class="inline" /> Retry</button>
	</Notice>
{:else if data === null}
	<div class="space-y-3" aria-busy="true">
		<div class="skeleton h-20"></div>
		<div class="skeleton h-48"></div>
	</div>
{:else}
	<div class={loading ? 'opacity-70' : ''}>{@render children(data)}</div>
{/if}
