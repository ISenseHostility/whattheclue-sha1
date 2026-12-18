const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];
const DAYS = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday'];
const LONG_MONTHS = [
	'January',
	'February',
	'March',
	'April',
	'May',
	'June',
	'July',
	'August',
	'September',
	'October',
	'November',
	'December'
];

// Game dates are calendar dates in the game's time zone ("2026-03-01"); they
// are formatted without any time-zone conversion.
function parts(date: string): [number, number, number] {
	const [y, m, d] = date.split('-').map(Number);
	return [y, m, d];
}

export function shortDate(date: string): string {
	const [y, m, d] = parts(date);
	return `${d} ${MONTHS[m - 1]} ${y}`;
}

export function longDate(date: string): string {
	const [y, m, d] = parts(date);
	const dow = new Date(Date.UTC(y, m - 1, d)).getUTCDay();
	return `${DAYS[dow]} ${d} ${LONG_MONTHS[m - 1]} ${y}`;
}

// Dates and times are formatted for APP_LOCALE (the interface text itself is
// English); an unknown tag falls back to the browser's own locale.
let locale: string | undefined;

export function setLocale(tag: string | undefined): void {
	try {
		locale = tag ? Intl.getCanonicalLocales(tag)[0] : undefined;
	} catch {
		locale = undefined;
	}
}

export function dateTime(iso: string | null | undefined): string {
	if (!iso) return '—';
	const d = new Date(iso);
	if (Number.isNaN(d.getTime())) return '—';
	return d.toLocaleString(locale, {
		day: 'numeric',
		month: 'short',
		hour: '2-digit',
		minute: '2-digit'
	});
}

export function clockTime(iso: string): string {
	const d = new Date(iso);
	return d.toLocaleTimeString(locale, { hour: '2-digit', minute: '2-digit' });
}

export function plural(n: number, one: string, many = one + 's'): string {
	return `${n} ${n === 1 ? one : many}`;
}

export function usd(v: number, digits = 2): string {
	if (v > 0 && v < 0.01 && digits <= 2) digits = 4;
	return '$' + v.toFixed(digits);
}

export function compact(n: number): string {
	if (n >= 1_000_000) return (n / 1_000_000).toFixed(n >= 10_000_000 ? 0 : 1) + 'M';
	if (n >= 10_000) return Math.round(n / 1000) + 'k';
	if (n >= 1000) return (n / 1000).toFixed(1) + 'k';
	return String(n);
}

export function percent(v: number, digits = 0): string {
	return (v * 100).toFixed(digits) + '%';
}

export function countdown(ms: number): string {
	const s = Math.max(0, Math.floor(ms / 1000));
	const h = Math.floor(s / 3600);
	const m = Math.floor((s % 3600) / 60);
	const sec = s % 60;
	const pad = (n: number) => String(n).padStart(2, '0');
	return `${pad(h)}:${pad(m)}:${pad(sec)}`;
}

export function difficultyLabel(d: number): string {
	return ['', 'Gentle', 'Easy', 'Moderate', 'Hard', 'Fiendish'][d] ?? 'Moderate';
}

/** A random key that makes a guess submission safe to retry. */
export function newKey(): string {
	// randomUUID needs a secure context; fall back to random bytes elsewhere.
	const c: Crypto = globalThis.crypto;
	if (typeof c.randomUUID === 'function') return c.randomUUID();
	const bytes = new Uint8Array(16);
	c.getRandomValues(bytes);
	return Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('');
}
