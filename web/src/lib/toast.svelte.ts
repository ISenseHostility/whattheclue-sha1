export interface Toast {
	id: number;
	text: string;
	tone: 'info' | 'good' | 'bad';
}

class Toasts {
	items = $state<Toast[]>([]);
	#next = 1;

	show(text: string, tone: Toast['tone'] = 'info', ms = 4000) {
		const id = this.#next++;
		this.items = [...this.items.slice(-2), { id, text, tone }];
		setTimeout(() => this.dismiss(id), ms);
	}

	dismiss(id: number) {
		this.items = this.items.filter((t) => t.id !== id);
	}
}

export const toasts = new Toasts();
