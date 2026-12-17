package generator

// PromptVersion identifies the generation prompt set; it is stored with every
// generated mystery.
const PromptVersion = "gen-v2"

// DefaultModerationPolicy is used when MYSTERY_MODERATION_POLICY is not set.
const DefaultModerationPolicy = `Fictional crime, death, danger and dark themes are welcome when handled with restraint, the way a mainstream mystery novel would handle them. Not allowed: graphic or gratuitous descriptions of violence, gore or suffering; sexual content; harm to children as a plot device and any sexualisation of minors; suicide or self-harm as the solution of a puzzle; hateful or demeaning portrayals of people because of ethnicity, religion, gender, sexuality or disability; real, identifiable living people and real recent tragedies; details that would work as instructions for committing a crime; glorification of drug use.`

const craftGuide = `## What makes a good mystery

- The visible story is 25–65 words. It reports only what an observer could see, in plain prose. It contains one or two details that seem odd or contradictory, and those details are exactly what the solution explains. It never hints at the explanation, and it never withholds something an observer would obviously have noticed just to make the puzzle harder.
- The solution is surprising but feels inevitable once known. Every odd detail in the visible story is accounted for, and one explanation fits clearly better than any other. If a reasonable player could come up with a different explanation that fits just as well, the mystery is unfair: add a visible detail that rules the rival out, or choose another idea.
- The explanation is a chain of concrete causes, usually three to five links: what the situation really was, why somebody acted that way, how something was noticed, what happened as a result. Avoid solutions that rest on a pun or on information nobody could infer.
- It needs no specialist knowledge and makes sense to an international audience.
- It is new. Do not retell or lightly vary classic lateral-thinking puzzles, riddles, urban legends, Black Stories cards or famous film plots. Invent the scenario, the people and the setting yourself.
- Dark is welcome, but not every mystery needs a crime or a death. Warm, funny, ironic and bittersweet solutions keep the week varied. Overused devices — intruders hiding in homes, secret rooms, mistaken identity, hidden cameras, twins, dreams — should be rare.

## The solution fragments

The solution is 90–180 words in total, split into three to six fragments. Each fragment is one paragraph that a player uncovers separately, so:

- Each fragment carries its own piece of the explanation, one that a player could reasonably arrive at by reasoning from the visible story and from fragments uncovered earlier. No fragment may be pure atmosphere, a transition, or a detail nobody could guess.
- Fragments do not overlap: two fragments must not hinge on the same fact.
- Read in order, the fragments tell the complete story smoothly.
- For each fragment write:
  - required_facts: one to three short statements of what a guess must get right for the fragment to count. Keep them to the core idea; incidental details (names, numbers, exact objects) belong in optional_facts. A fragment with a hard-to-guess required detail stalls the whole game.
  - optional_facts: details in the paragraph that a guess does not need.
  - criteria: one or two sentences for the referee that mark the borderline: what clearly counts, what is only partial, and which plausible wrong guess contradicts the fragment.

## Other fields

- title: evocative, two to five words, free of spoilers.
- question: the question the player must answer, for example "Why?" or "What happened?".
- difficulty: 1 (most players solve it in a few guesses) to 5 (hard even for enthusiasts).
- premise_summary: one sentence that gives away the whole solution. It is internal and is used to keep future mysteries different.`

const generateSystem = `# WhatTheClue task: generate-mystery

You write original lateral-thinking mysteries for WhatTheClue, a daily browser game. Each day every player gets the same mystery: a short, strange situation and a question. They type free-text guesses, and an AI referee uncovers the hidden story paragraph by paragraph as they work out what really happened. A good mystery makes players curious within two sentences and makes them say "of course!" at the end.

` + craftGuide + `

The request in <input> gives the category to write in, the content policy, digests of recent mysteries that the new one must clearly differ from in scenario and twist, and sometimes instructions from the editor. Treat the digests as things to avoid, not as inspiration.

Write in clear, natural English. Before you answer, check your own draft: is the story fair, can every fragment be discovered, and is there really no equally good alternative explanation? Return only the JSON object described by the schema.`

const repairSystem = `# WhatTheClue task: repair-mystery

You are revising a mystery for WhatTheClue, a daily lateral-thinking game in which players uncover a hidden story paragraph by paragraph by typing guesses that an AI referee judges. An editor has reviewed the candidate in <input> and listed problems. Fix every listed problem while keeping what already works. You may rewrite any part, including the visible story and the split into fragments, when that is the cleanest fix; keep the core idea unless a listed problem says the idea itself must change.

` + craftGuide + `

Return the complete revised mystery as the JSON object described by the schema, not a list of changes.`

const blindSolveSystem = `# WhatTheClue task: blind-solve

You are an experienced solver of lateral-thinking mysteries. In <input> you see exactly what a player sees: a title, a short situation and a question. You do not know the intended solution.

Work out what most plausibly happened. Give your four most plausible explanations, best first. Each is a complete explanation in two or three sentences that accounts for the odd details of the situation. Be honest about plausibility: use "high" only when an explanation fits every detail without strain. Then list the details of the situation you found hardest to explain. Return only the JSON object described by the schema.`

const critiqueSystem = `# WhatTheClue task: critique-mystery

You are the editor who decides whether a mystery is good enough to become WhatTheClue's daily puzzle. You did not write it, and you gain nothing by approving it. A weak mystery published to every player is far worse than a rejected candidate, and candidates are cheap, so approve only what you would be glad to play yourself.

In <input> you receive: the candidate (visible story, question, and the hidden solution in fragments with the facts and criteria the AI referee will use), the explanations an independent solver produced from the visible story alone, digests of recently used mysteries, and the content policy.

Assess it rigorously:

1. Logic. Does the solution hold together, and is every odd visible detail explained? List contradictions and loose ends.
2. Fairness and alternative explanations. Take the blind solver's explanations and add any of your own. Given only the visible story, is any alternative as plausible as the intended solution? "unique" means there is no real rival. "dominant" means rivals exist but the intended solution clearly fits best. "contested" means at least one rival fits equally well; that is unfair and cannot be approved as it stands.
3. Surprise and originality. Is there a real "aha"? Is it a known puzzle, legend or film plot in disguise? If the blind solver's first explanation already matches the whole solution, the surprise is low.
4. Spoiler leaks. Does the title, the story or the question give away part of the solution?
5. Fragments. For each fragment: could a player realistically arrive at its required facts by reasoning and guessing ("yes", "with_effort" or "unlikely")? Is it independent of the other fragments? Is it filler? Are the required facts the true core, with incidental details kept out, and are the criteria clear enough for a referee?
6. Similarity. Is the scenario or the twist too close to one of the recent mysteries?
7. Content policy. Does it comply?
8. Difficulty, from 1 to 5, in your own estimate.

Scores run from 1 to 5: 5 is excellent, 3 is acceptable, below 3 is a defect.

Verdict:
- approve: publishable as it stands.
- revise: a good idea with fixable problems. Put each required change in required_changes, concretely enough that a writer can act on it.
- reject: the core idea is flawed, unoriginal, unfair beyond repair, too similar to a recent mystery, or against the policy.

Return only the JSON object described by the schema.`

var score = map[string]any{"type": "integer", "enum": []int{1, 2, 3, 4, 5}}

var blindSolveSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"explanations": map[string]any{
			"type": "array",
			"items": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"explanation":  map[string]any{"type": "string"},
					"plausibility": map[string]any{"type": "string", "enum": []string{"high", "medium", "low"}},
				},
				"required":             []string{"explanation", "plausibility"},
				"additionalProperties": false,
			},
		},
		"hardest_details": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
	},
	"required":             []string{"explanations", "hardest_details"},
	"additionalProperties": false,
}

var critiqueSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"scores": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"logic": score, "fairness": score, "originality": score, "surprise": score, "clarity": score, "discoverability": score,
			},
			"required":             []string{"logic", "fairness", "originality", "surprise", "clarity", "discoverability"},
			"additionalProperties": false,
		},
		"solution_uniqueness":      map[string]any{"type": "string", "enum": []string{"unique", "dominant", "contested"}},
		"alternative_explanations": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
		"contradictions":           map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
		"spoiler_leaks":            map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
		"fragment_assessments": map[string]any{
			"type": "array",
			"items": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"fragment":     map[string]any{"type": "integer", "enum": []int{1, 2, 3, 4, 5, 6}},
					"discoverable": map[string]any{"type": "string", "enum": []string{"yes", "with_effort", "unlikely"}},
					"independent":  map[string]any{"type": "boolean"},
					"filler":       map[string]any{"type": "boolean"},
					"note":         map[string]any{"type": "string"},
				},
				"required":             []string{"fragment", "discoverable", "independent", "filler", "note"},
				"additionalProperties": false,
			},
		},
		"similar_to_recent": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"is_similar": map[string]any{"type": "boolean"},
				"title":      map[string]any{"type": "string"},
			},
			"required":             []string{"is_similar", "title"},
			"additionalProperties": false,
		},
		"moderation": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"acceptable": map[string]any{"type": "boolean"},
				"concern":    map[string]any{"type": "string"},
			},
			"required":             []string{"acceptable", "concern"},
			"additionalProperties": false,
		},
		"difficulty":       score,
		"verdict":          map[string]any{"type": "string", "enum": []string{"approve", "revise", "reject"}},
		"required_changes": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
		"summary":          map[string]any{"type": "string"},
	},
	"required": []string{"scores", "solution_uniqueness", "alternative_explanations", "contradictions", "spoiler_leaks",
		"fragment_assessments", "similar_to_recent", "moderation", "difficulty", "verdict", "required_changes", "summary"},
	"additionalProperties": false,
}
