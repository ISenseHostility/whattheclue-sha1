import { api, onSessionRefresh, refreshSession, setCsrf } from './api.ts';
import { setLocale } from './format.ts';
import type { AppConfig, Me } from './types.ts';

// Application-wide identity and configuration. Nothing sensitive is stored in
// the browser: the session is an HttpOnly cookie, and this state is rebuilt
// from the API on every page load.
class Session {
	me = $state<Me | null>(null);
	config = $state<AppConfig | null>(null);
	ready = $state(false);
	error = $state<string | null>(null);

	get signedIn() {
		return !!this.me && !this.me.guest;
	}
	get admin() {
		return !!this.me?.admin;
	}

	apply(me: Me) {
		this.me = me;
		setCsrf(me.csrf_token);
	}

	async boot() {
		this.error = null;
		try {
			const [me, config] = await Promise.all([refreshSession(), api.get<AppConfig>('/config')]);
			this.apply(me);
			this.config = config;
			setLocale(config.locale);
			this.ready = true;
		} catch (err) {
			this.error =
				err instanceof Error && err.message
					? err.message
					: "We couldn't reach WhatTheClue. Please try again.";
		}
	}

	/** Re-reads the identity, e.g. after signing out or deleting the account. */
	async reload() {
		this.apply(await refreshSession());
	}
}

export const session = new Session();
onSessionRefresh((me) => session.apply(me));
