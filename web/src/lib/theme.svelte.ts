type Theme = 'dark' | 'light';

function current(): Theme {
	if (typeof document === 'undefined') return 'dark';
	return document.documentElement.getAttribute('data-theme') === 'light' ? 'light' : 'dark';
}

class ThemeState {
	value = $state<Theme>(current());

	set(next: Theme) {
		this.value = next;
		document.documentElement.setAttribute('data-theme', next);
		document
			.querySelector('meta[name="theme-color"]')
			?.setAttribute('content', next === 'light' ? '#f3eee2' : '#100f0d');
		try {
			localStorage.setItem('wtc-theme', next);
		} catch {
			// Private browsing: the choice simply lasts for this visit.
		}
	}

	toggle() {
		this.set(this.value === 'dark' ? 'light' : 'dark');
	}
}

export const theme = new ThemeState();
