<script lang="ts">
	import { goto } from '$app/navigation';
	import MysteryForm, { type Draft } from '#lib/admin/MysteryForm.svelte';
	import { toPayload } from '#lib/admin/payload.ts';
	import { api, ApiError } from '#lib/api.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	const blank = () => ({ body: '', required_facts: [] as string[], optional_facts: [] as string[], criteria: '' });
	let draft = $state<Draft>({
		title: '',
		category: 'crime',
		difficulty: 3,
		story: '',
		question: '',
		premise_summary: '',
		fragments: [blank(), blank(), blank()]
	});
	let issues = $state<string[]>([]);
	let busy = $state(false);

	async function save(d: Draft) {
		busy = true;
		issues = [];
		try {
			const res = await api.post<{ id: string }>('/admin/mysteries', { ...toPayload(d), approve: false });
			toasts.show('Mystery saved for review.', 'good');
			await goto(`/admin/mysteries/${res.id}`);
		} catch (err) {
			if (err instanceof ApiError) {
				issues = err.fields.mystery ? err.fields.mystery.split('\n') : [err.message];
			} else throw err;
		} finally {
			busy = false;
		}
	}
</script>

<svelte:head><title>New mystery — Admin — WhatTheClue</title></svelte:head>

<a class="btn btn-ghost btn-sm -ml-2" href="/admin/mysteries">← Mysteries</a>
<h1 class="mt-2 text-3xl">Write a mystery</h1>
<p class="mt-2 max-w-2xl text-soft">
	The mystery is saved as “needs review”. Open it afterwards to preview it, test guesses against the referee, and approve it.
</p>
<div class="card mt-5 p-5 sm:p-7">
	<MysteryForm bind:draft {issues} {busy} submitLabel="Save for review" onsubmit={save} />
</div>
