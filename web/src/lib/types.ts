export interface AppConfig {
	app_name: string;
	environment: string;
	public_url: string;
	timezone: string;
	locale: string;
	registration_enabled: boolean;
	guest_leaderboard_enabled: boolean;
	email_enabled: boolean;
	email_verification_required: boolean;
	max_guess_length: number;
	mock_ai: boolean;
	version: string;
}

export interface Me {
	guest: boolean;
	username: string | null;
	email: string | null;
	email_verified: boolean;
	admin: boolean;
	guest_alias: string | null;
	csrf_token: string;
	member_since: string | null;
}

export interface FragmentView {
	position: number;
	discovered: boolean;
	text?: string;
	guess_seq?: number;
}

export type Outcome = 'discovered' | 'warm' | 'already' | 'none';

/** The referee's yes/no answer to a guess, question or statement. */
export type Answer = 'yes' | 'no' | 'irrelevant';

export interface GuessView {
	seq: number;
	text: string;
	outcome: Outcome;
	revealed: number;
	answer?: Answer;
	message: string;
}

export interface Streak {
	current: number;
	longest: number;
	solved_today: boolean;
	at_risk: boolean;
}

export type GameStatus = 'not_started' | 'in_progress' | 'solved' | 'gave_up';

export interface GameState {
	kind: 'daily' | 'archive' | 'tutorial';
	number?: number;
	date?: string;
	title: string;
	story: string;
	question: string;
	difficulty: number;
	status: GameStatus;
	guess_count: number;
	fragment_count: number;
	found_count: number;
	fragments: FragmentView[];
	guesses: GuessView[];
	official: boolean;
	counts_for_day: boolean;
	share?: { text: string; url: string };
	streak?: Streak;
	rank?: { rank: number; total: number };
	prev_number?: number;
	next_number?: number;
	next_mystery_at: string;
	max_guess_length: number;
}

export interface GuessResult {
	guess: GuessView;
	replayed: boolean;
	state: GameState;
}

export interface ArchiveEntry {
	number: number;
	date: string;
	title: string;
	difficulty: number;
	status: GameStatus;
	score?: number;
	official: boolean;
	is_today: boolean;
}

export interface Paged<T> {
	items: T[];
	total: number;
	page: number;
	page_size: number;
	pages: number;
}

export interface LeaderboardRow {
	rank: number;
	name: string;
	guest: boolean;
	score: number;
	completed_at: string;
	me: boolean;
}

export interface Leaderboard {
	date: string;
	number: number;
	is_today: boolean;
	final: boolean;
	rows: LeaderboardRow[];
	total: number;
	page: number;
	page_size: number;
	pages: number;
	me?: LeaderboardRow;
	prev_date?: string;
	next_date?: string;
	hint: string;
	guest_alias?: string;
	guests_listed: boolean;
}

export interface Stats {
	played: number;
	solved: number;
	gave_up: number;
	in_progress: number;
	official_solved: number;
	solve_rate: number;
	total_guesses: number;
	average_score: number | null;
	best_score: number | null;
	streak: Streak;
	distribution: { label: string; count: number }[];
	history: {
		number: number;
		date: string;
		title: string;
		status: GameStatus;
		score: number;
		official: boolean;
	}[];
}
