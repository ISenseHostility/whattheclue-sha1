import type { Draft } from './MysteryForm.svelte';

// The API rejects unknown fields, so only the editable ones are sent.
export function toPayload(d: Draft) {
	return {
		title: d.title.trim(),
		category: d.category,
		difficulty: Number(d.difficulty),
		story: d.story.trim(),
		question: d.question.trim(),
		premise_summary: d.premise_summary.trim(),
		fragments: d.fragments.map((f) => ({
			body: f.body.trim(),
			required_facts: f.required_facts,
			optional_facts: f.optional_facts,
			criteria: f.criteria.trim()
		}))
	};
}
