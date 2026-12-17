<script lang="ts">
	interface Props {
		name:
			| 'sun'
			| 'moon'
			| 'menu'
			| 'close'
			| 'user'
			| 'check'
			| 'copy'
			| 'share'
			| 'arrow-left'
			| 'arrow-right'
			| 'flame'
			| 'trophy'
			| 'lock'
			| 'search'
			| 'alert'
			| 'info'
			| 'refresh'
			| 'eye'
			| 'flag';
		size?: number;
		class?: string;
	}
	let { name, size = 20, class: cls = '' }: Props = $props();

	const paths: Record<Props['name'], string> = {
		sun: 'M12 4V2m0 20v-2M4 12H2m20 0h-2M6.3 6.3 4.9 4.9m14.2 14.2-1.4-1.4M6.3 17.7l-1.4 1.4M19.1 4.9l-1.4 1.4M16 12a4 4 0 1 1-8 0 4 4 0 0 1 8 0Z',
		moon: 'M20 14.5A8.5 8.5 0 0 1 9.5 4a7 7 0 1 0 10.5 10.5Z',
		menu: 'M4 7h16M4 12h16M4 17h16',
		close: 'M6 6l12 12M18 6 6 18',
		user: 'M16 8a4 4 0 1 1-8 0 4 4 0 0 1 8 0ZM4.5 20a7.5 7.5 0 0 1 15 0',
		check: 'M5 12.5l4.5 4.5L19 7.5',
		copy: 'M9 9h10v11H9zM5 15V4h10',
		share: 'M12 15V3m0 0L8 7m4-4 4 4M5 12v8h14v-8',
		'arrow-left': 'M19 12H5m0 0 6-6m-6 6 6 6',
		'arrow-right': 'M5 12h14m0 0-6-6m6 6-6 6',
		flame: 'M12 21c3.9 0 6.5-2.6 6.5-6.2 0-2.9-1.7-4.6-3.2-6.3C14 7 13 5.5 13 3c-3 1.5-6.5 5-6.5 9.5 0 .9.2 1.7.5 2.300C7.9 13.8 8.5 13 9.5 12.500c-.2 2.5 1.2 3.3 1.2 5 0 1-.6 1.8-1.4 2.3.8.8 1.7 1.2 2.7 1.200Z',
		trophy: 'M8 4h8v5a4 4 0 0 1-8 0V4Zm0 2H4.500c0 3 1.5 4.5 3.5 4.500M16 6h3.500c0 3-1.5 4.5-3.5 4.500M12 13v4m-3.5 3h7M10 17h4',
		lock: 'M7 11V8a5 5 0 0 1 10 0v3M5.5 11h13v9h-13z',
		search: 'M10.5 17a6.5 6.5 0 1 0 0-13 6.5 6.5 0 0 0 0 13Zm9 3-4.3-4.3',
		alert: 'M12 9v4m0 3.500v.01M10.3 4.2 2.8 17.500A2 2 0 0 0 4.5 20.500h15a2 2 0 0 0 1.7-3L13.7 4.200a2 2 0 0 0-3.4 0Z',
		info: 'M12 11v6m0-9.500v.01M21 12a9 9 0 1 1-18 0 9 9 0 0 1 18 0Z',
		refresh: 'M20 11a8 8 0 0 0-14.5-4M4 4v4h4m-4 5a8 8 0 0 0 14.5 4M20 20v-4h-4',
		eye: 'M2.5 12S6 5.5 12 5.5 21.5 12 21.5 12 18 18.5 12 18.5 2.5 12 2.5 12Zm9.5 3a3 3 0 1 0 0-6 3 3 0 0 0 0 6Z',
		flag: 'M5 21V4m0 1h11l-2 4 2 4H5'
	};
</script>

<svg
	class={cls}
	width={size}
	height={size}
	viewBox="0 0 24 24"
	fill="none"
	stroke="currentColor"
	stroke-width="1.7"
	stroke-linecap="round"
	stroke-linejoin="round"
	aria-hidden="true"
	focusable="false"
>
	<path d={paths[name]} />
</svg>
