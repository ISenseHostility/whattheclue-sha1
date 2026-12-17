import type { Me } from './types.ts';

/** An error returned by the WhatTheClue API, or a network failure (status 0). */
export class ApiError extends Error {
	status: number;
	code: string;
	fields: Record<string, string>;
	retryAfter: number;
	requestId: string;

	constructor(
		status: number,
		code: string,
		message: string,
		extra: { fields?: Record<string, string>; retryAfter?: number; requestId?: string } = {}
	) {
		super(message);
		this.name = 'ApiError';
		this.status = status;
		this.code = code;
		this.fields = extra.fields ?? {};
		this.retryAfter = extra.retryAfter ?? 0;
		this.requestId = extra.requestId ?? '';
	}

	/** True when the request never reached a decision (offline, timeout, 5xx). */
	get transient(): boolean {
		return this.status === 0 || this.status === 429 || this.status >= 500;
	}
}

// The CSRF token lives in memory only. It is derived from the session cookie
// on the server and handed out by GET /api/v1/me; it is never persisted.
let csrfToken = '';
let onSession: ((me: Me) => void) | null = null;

export function setCsrf(token: string) {
	csrfToken = token;
}

/** Registers the callback that receives a refreshed identity. */
export function onSessionRefresh(fn: (me: Me) => void) {
	onSession = fn;
}

interface Options {
	body?: unknown;
	signal?: AbortSignal;
	timeoutMs?: number;
	retried?: boolean;
}

async function raw(method: string, path: string, opts: Options): Promise<Response> {
	const headers: Record<string, string> = { Accept: 'application/json' };
	if (method !== 'GET') {
		headers['Content-Type'] = 'application/json';
		headers['X-CSRF-Token'] = csrfToken;
	}
	const ctrl = new AbortController();
	const timer = setTimeout(() => ctrl.abort(), opts.timeoutMs ?? 45_000);
	opts.signal?.addEventListener('abort', () => ctrl.abort(), { once: true });
	try {
		return await fetch('/api/v1' + path, {
			method,
			headers,
			body: method === 'GET' ? undefined : JSON.stringify(opts.body ?? {}),
			credentials: 'same-origin',
			cache: 'no-store',
			signal: ctrl.signal
		});
	} finally {
		clearTimeout(timer);
	}
}

export async function refreshSession(): Promise<Me> {
	const res = await raw('GET', '/me', {});
	if (!res.ok) throw await toError(res);
	const me = (await res.json()) as Me;
	csrfToken = me.csrf_token;
	onSession?.(me);
	return me;
}

async function toError(res: Response): Promise<ApiError> {
	let code = 'http_' + res.status;
	let message = 'Something went wrong. Please try again.';
	let fields: Record<string, string> | undefined;
	let retryAfter = Number(res.headers.get('Retry-After') ?? 0) || 0;
	let requestId = res.headers.get('X-Request-Id') ?? '';
	try {
		const data = await res.json();
		if (data && data.error) {
			code = data.error.code ?? code;
			message = data.error.message ?? message;
			fields = data.error.fields;
			retryAfter = data.error.retry_after ?? retryAfter;
			requestId = data.error.request_id ?? requestId;
		}
	} catch {
		if (res.status === 502 || res.status === 503 || res.status === 504) {
			message = 'WhatTheClue is temporarily unreachable. Please try again in a moment.';
		}
	}
	return new ApiError(res.status, code, message, { fields, retryAfter, requestId });
}

export async function request<T>(method: string, path: string, opts: Options = {}): Promise<T> {
	let res: Response;
	try {
		res = await raw(method, path, opts);
	} catch (err) {
		if (opts.signal?.aborted) throw err;
		const offline = typeof navigator !== 'undefined' && navigator.onLine === false;
		throw new ApiError(
			0,
			'network',
			offline
				? "You appear to be offline. Check your connection and try again."
				: "We couldn't reach WhatTheClue. Check your connection and try again."
		);
	}
	if (res.ok) {
		if (res.status === 204) return undefined as T;
		return (await res.json()) as T;
	}
	const err = await toError(res);
	// An expired session or a stale CSRF token is repaired once, transparently.
	if (!opts.retried && (err.code === 'no_session' || err.code === 'csrf') && path !== '/me') {
		await refreshSession();
		return request<T>(method, path, { ...opts, retried: true });
	}
	throw err;
}

export const api = {
	get: <T>(path: string, signal?: AbortSignal) => request<T>('GET', path, { signal }),
	post: <T>(path: string, body?: unknown, opts: Options = {}) =>
		request<T>('POST', path, { ...opts, body }),
	put: <T>(path: string, body?: unknown) => request<T>('PUT', path, { body }),
	del: <T>(path: string, body?: unknown) => request<T>('DELETE', path, { body })
};

export function errorMessage(err: unknown): string {
	if (err instanceof ApiError) return err.message;
	return 'Something went wrong. Please try again.';
}

export function query(params: Record<string, string | number | undefined | null>): string {
	const q = new URLSearchParams();
	for (const [k, v] of Object.entries(params)) {
		if (v !== undefined && v !== null && v !== '') q.set(k, String(v));
	}
	const s = q.toString();
	return s ? '?' + s : '';
}
