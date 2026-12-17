<script lang="ts">
	import Notice from '#lib/components/Notice.svelte';
</script>

<svelte:head>
	<title>Privacy — WhatTheClue</title>
</svelte:head>

<div class="mx-auto max-w-2xl">
	<p class="eyebrow">Legal</p>
	<h1 class="mt-2 text-4xl">Privacy policy</h1>
	<Notice tone="warn" class="mt-5">
		<strong>Draft.</strong> This text describes how the software handles data. It has not been reviewed by a lawyer. The operator of this site must review it, add their identity and contact details, and adapt it to the laws that apply to them before relying on it.
	</Notice>
	<div class="prose-wtc mt-6">
		<h2>Who is responsible</h2>
		<p>
			This site is run by its operator. <em>[Operator: add your name or company, address and a contact email address here.]</em>
		</p>

		<h2>What we store</h2>
		<h3>When you play as a guest</h3>
		<ul>
			<li>A random session identifier, kept in a cookie, so the game can remember your progress.</li>
			<li>Your game data: the guesses you submit, which parts you uncovered, your results and your statistics.</li>
			<li>A display name, only if you choose one to appear on a leaderboard.</li>
		</ul>
		<h3>When you create an account</h3>
		<ul>
			<li>Your username, which is shown publicly on leaderboards.</li>
			<li>Your email address, used only for password resets and essential account notices.</li>
			<li>A one-way hash of your password (Argon2id). We never store the password itself.</li>
			<li>The game data listed above, now linked to your account.</li>
		</ul>
		<h3>Technical data</h3>
		<ul>
			<li>Server logs contain the time, the page or API route requested, the response status and a shortened, hashed form of your network address. They are used to keep the service running and to prevent abuse.</li>
			<li>Your network address is used in memory for rate limiting and is stored only in hashed form.</li>
		</ul>

		<h2>Cookies and browser storage</h2>
		<p>
			We use one strictly necessary cookie that keeps you signed in or remembers your guest progress. It cannot be read by scripts. Your browser also stores your theme preference and any guess you were still typing. We do not use advertising or tracking cookies, and there are no third-party trackers on this site.
		</p>

		<h2>How guesses are processed</h2>
		<p>
			To judge a guess, its text is sent to our AI provider, Anthropic, together with the mystery it belongs to. Your account details, email address and network address are not sent. Please don't put personal information in a guess. Anthropic processes this text on our behalf under its own terms and data-retention rules.
		</p>

		<h2>What is public</h2>
		<p>
			Daily leaderboards show the username (or the display name a guest chose), the number of guesses and the time the mystery was solved. Nothing else about you is published.
		</p>

		<h2>How long we keep data</h2>
		<ul>
			<li>Account data is kept until you delete your account.</li>
			<li>Guest data is deleted automatically after a long period of inactivity.</li>
			<li>Sessions expire automatically; password-reset links expire after one hour.</li>
		</ul>

		<h2>Your choices</h2>
		<ul>
			<li>You can delete your account, with all of its data, at any time from the <a href="/account">account page</a>.</li>
			<li>You can play without an account, and without ever appearing on a leaderboard.</li>
			<li>Depending on where you live you may have rights to access, correct or erase your data, or to object to its use. Contact the operator to exercise them.</li>
		</ul>

		<h2>Changes</h2>
		<p>If this policy changes in a meaningful way, the new version will be published on this page.</p>
	</div>
</div>
