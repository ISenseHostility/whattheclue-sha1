<script lang="ts">
	import { countdown } from '#lib/format.ts';

	interface Props {
		to: string;
		onelapsed?: () => void;
	}
	let { to, onelapsed }: Props = $props();
	let now = $state(Date.now());
	let fired = false;

	const remaining = $derived(new Date(to).getTime() - now);

	$effect(() => {
		// Restart when the target changes.
		void to;
		fired = false;
		now = Date.now();
		const timer = setInterval(() => {
			now = Date.now();
			if (!fired && new Date(to).getTime() - now <= 0) {
				fired = true;
				// A second of grace so the server has certainly rolled over.
				setTimeout(() => onelapsed?.(), 1200);
			}
		}, 1000);
		return () => clearInterval(timer);
	});
</script>

<time class="num" datetime={to} aria-label="Time until the next mystery">{countdown(remaining)}</time>
