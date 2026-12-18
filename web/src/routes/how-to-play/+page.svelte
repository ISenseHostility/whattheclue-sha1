<script lang="ts">
	import Game from '#lib/components/Game.svelte';

	const suggestions = [
		'He took the photo in a mirror, so it showed the room behind him',
		'Was someone hiding under his bed?',
		'He pretended nothing was wrong and calmly left the room',
		'He called the police and they caught the intruder'
	];
</script>

<svelte:head>
	<title>How to play — WhatTheClue</title>
</svelte:head>

<div class="mx-auto max-w-3xl">
	<p class="eyebrow">Field manual</p>
	<h1 class="mt-2 text-4xl">How to play</h1>
	<p class="mt-3 font-serif text-xl text-soft">
		Every day there is one strange little story with a hidden explanation. Work out what really happened — in as few guesses as you can.
	</p>

	<ol class="mt-8 grid gap-3 sm:grid-cols-2">
		<li class="card p-5">
			<p class="num text-sm text-amber">01</p>
			<h2 class="mt-1 text-xl">Read the case</h2>
			<p class="mt-2 text-soft">You get a short story and a question. The explanation is hidden behind black bars, split into a few parts.</p>
		</li>
		<li class="card p-5">
			<p class="num text-sm text-amber">02</p>
			<h2 class="mt-1 text-xl">Say what you think happened, or ask</h2>
			<p class="mt-2 text-soft">
				Write a theory in your own words, in English or Dutch, or ask a yes/no question, like “Is there a train?”. You don't need the exact
				wording — the meaning is what counts. The referee answers every guess with yes or no.
			</p>
		</li>
		<li class="card p-5">
			<p class="num text-sm text-amber">03</p>
			<h2 class="mt-1 text-xl">Uncover the story</h2>
			<p class="mt-2 text-soft">If your guess describes one of the hidden parts, that part is revealed. One good guess can uncover several parts at once.</p>
		</li>
		<li class="card p-5">
			<p class="num text-sm text-amber">04</p>
			<h2 class="mt-1 text-xl">Every guess counts</h2>
			<p class="mt-2 text-soft">
				Each accepted guess or question costs one point, hit or miss. Your score is the number of guesses you needed. Lower is better.
			</p>
		</li>
	</ol>

	<h2 class="mt-12 text-2xl">Try it: a practice case</h2>
	<p class="mt-2 text-soft">
		This one is on the house. It never counts towards your statistics, your streak or any leaderboard, and you can replay it as often as you like.
	</p>
	<div class="mt-5">
		<Game target="tutorial" {suggestions} />
	</div>

	<div class="prose-wtc mt-12">
		<h2>What the referee says</h2>
		<ul>
			<li><strong>“You uncovered part of the story.”</strong> Your guess matched one hidden part.</li>
			<li><strong>“You uncovered 2 parts of the story.”</strong> One guess, several parts. Efficient.</li>
			<li><strong>“No new discoveries.”</strong> Nothing matched. It still costs a point.</li>
			<li><strong>“You've already uncovered that part.”</strong> True, but you knew that already. It still costs a point.</li>
			<li><strong>“Warm — you're onto something.”</strong> Close to a hidden part, but not quite there. Be more specific.</li>
		</ul>

		<h2>Yes, no, or doesn't matter</h2>
		<p>The referee knows the whole story and answers every question and every theory:</p>
		<ul>
			<li><strong>“Yes.”</strong> or <strong>“No.”</strong> For a story about a music box that plays by itself at night, “Is there a train?” and “a train makes it play” get a yes; “Is the old owner involved?” and “the old owner is haunting the shop” get a no.</li>
			<li><strong>“That doesn't matter to the story.”</strong> The story doesn't say, and it makes no difference to the explanation.</li>
			<li>Questions that can't be answered with yes or no (“Why did he leave?”) get no answer.</li>
			<li>A question costs a point, just like a theory. A question that already describes a hidden part (“Was someone hiding under the bed?”) uncovers it.</li>
		</ul>

		<h2>Good guesses</h2>
		<ul>
			<li>Be specific. “Something bad happened” reveals nothing; “the lift was broken” might.</li>
			<li>Use questions to test an idea, then turn what you learn into a theory.</li>
			<li>Guess causes, motives and consequences, not just objects.</li>
			<li>You can't change the rules by asking nicely. The referee only judges what happened in the story.</li>
		</ul>

		<h2>Streaks, the archive and the leaderboard</h2>
		<ul>
			<li>A new mystery appears every day at midnight (Amsterdam time).</li>
			<li>Solving the mystery on its own day is an <strong>official</strong> result: it extends your streak and puts you on that day's leaderboard.</li>
			<li>Older mysteries stay playable in the <a href="/archive">archive</a>. Those results are saved, but never affect streaks or leaderboards.</li>
			<li>Stuck? You can give up to read the full story. A surrendered case has no score and ends your streak.</li>
			<li>If the referee is unavailable, your guess is not counted. Just try again.</li>
		</ul>

		<h2>Do I need an account?</h2>
		<p>
			No. You can play as a guest straight away, and your progress is remembered in this browser. A free <a href="/register">account</a> keeps your history, statistics and streak on every device.
		</p>
	</div>
</div>
