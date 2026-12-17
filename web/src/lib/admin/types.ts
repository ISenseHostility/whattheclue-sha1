export interface ModelConfig {
	model: string;
	effort: string;
	max_tokens: number;
}

export interface AIConfig {
	provider: string;
	generation: ModelConfig;
	validation: ModelConfig;
	evaluation: ModelConfig;
	fallback_enabled: boolean;
	fallback?: ModelConfig;
	prompt_caching_enabled: boolean;
	evaluation_cache_enabled: boolean;
	generation_enabled: boolean;
	auto_approve: boolean;
	buffer_days: number;
	daily_budget_usd: number;
	generation_budget_share: number;
	generation_timeout_seconds: number;
	evaluation_timeout_seconds: number;
	max_concurrent_requests: number;
	max_repair_rounds: number;
	evaluation_prompt_version: string;
	generation_prompt_version: string;
}

export interface Budget {
	limit_usd: number;
	spent_usd: number;
	generation_spent_usd: number;
	generation_limit_usd: number;
	exhausted: boolean;
	generation_paused: boolean;
}

export interface Buffer {
	scheduled_ahead: number;
	approved_unassigned: number;
	pending_review: number;
	today_assigned: boolean;
	active_jobs: number;
}

export interface Overview {
	environment: string;
	timezone: string;
	today: string;
	now: string;
	build: { version: string; commit: string; built: string };
	alerts: { level: 'info' | 'warning' | 'critical'; message: string }[];
	activity: Record<string, number>;
	ai: AIConfig;
	budget: Budget | null;
	buffer: Buffer;
	buffer_ready: number;
	buffer_target: number;
	job_counts: Record<string, number>;
	mystery_counts: Record<string, number>;
	tasks: { name: string; last_run_at: string | null; last_ok_at: string | null; last_error: string; instance: string }[];
}

export interface MysteryListItem {
	id: string;
	status: 'pending_review' | 'approved' | 'rejected';
	source: string;
	kind: string;
	title: string;
	category: string;
	difficulty: number;
	locked: boolean;
	created_at: string;
	game_date: string | null;
	number: number | null;
	quality: Quality;
	generation_cost_usd: number;
	rejection_reason: string | null;
}

export interface Quality {
	rounds?: number;
	decision?: string;
	summary?: string;
	scores?: Record<string, number>;
	gate_reasons?: string[] | null;
	editor_difficulty?: number;
	solution_uniqueness?: string;
}

export interface Fragment {
	id?: string;
	position?: number;
	body: string;
	required_facts: string[];
	optional_facts: string[];
	criteria: string;
}

export interface Review {
	id: string;
	round: number;
	stage: string;
	verdict: string | null;
	// eslint-disable-next-line @typescript-eslint/no-explicit-any
	details: any;
	model: string | null;
	prompt_version: string | null;
	created_at: string;
}

export interface MysteryDetail {
	id: string;
	kind: string;
	status: 'pending_review' | 'approved' | 'rejected';
	source: string;
	title: string;
	story: string;
	question: string;
	difficulty: number;
	category: string;
	premise_summary: string;
	locked: boolean;
	generation: Record<string, string | number>;
	quality: Quality;
	rejection_reason: string | null;
	created_at: string;
	approved_at: string | null;
	fragments: Fragment[];
	number: number | null;
	game_date: string | null;
	reviews: Review[];
	structural_issues: string[];
	published: boolean;
}

export interface Job {
	id: string;
	status: string;
	trigger: string;
	category: string | null;
	instructions: string | null;
	source_mystery_id: string | null;
	attempts: number;
	max_attempts: number;
	run_after: string;
	last_error: string | null;
	outcome: string | null;
	result_mystery_id: string | null;
	created_at: string;
	started_at: string | null;
	finished_at: string | null;
	cost_usd: number;
}

export interface Usage {
	spend_today_usd: number;
	spend_month_usd: number;
	daily: { date: string; cost_usd: number; requests: number }[];
	by_model: {
		model: string;
		purpose: string;
		requests: number;
		input_tokens: number;
		output_tokens: number;
		thinking_tokens: number;
		cache_write_tokens: number;
		cache_read_tokens: number;
		cost_usd: number;
	}[];
	latency: { purpose: string; count: number; avg_ms: number; p50_ms: number; p95_ms: number; p99_ms: number }[];
	cache_hit_rate: number;
	evaluation_cache_hit_rate: number;
	requests_30d: number;
	failures_24h: number;
	failures_30d: number;
	failure_kinds: { kind: string; count: number }[];
	recent_failures: { at: string; purpose: string; model: string; kind: string; http_status: number; request_id: string }[];
	evaluation_requests_30d: number;
	guesses_30d: number;
	avg_cost_per_guess_usd: number;
	avg_cost_per_evaluation_request_usd: number;
	generation_costs: { mystery_id: string; title: string; status: string; requests: number; cost_usd: number }[];
}

export interface UsageResponse {
	ai: AIConfig;
	budget: Budget | null;
	buffer: Buffer;
	buffer_target: number;
	mystery_counts: Record<string, number>;
	usage: Usage;
}

export interface ScheduleDay {
	date: string;
	number: number | null;
	mystery_id: string | null;
	title: string | null;
	category: string | null;
	difficulty: number | null;
	locked: boolean;
}

export const CATEGORIES: Record<string, string> = {
	crime: 'Crime',
	psychological: 'Psychological',
	coincidence: 'Coincidence',
	accident: 'Accident',
	hidden_identity: 'Hidden identity',
	technology: 'Technology',
	historical: 'Historical',
	dark_humor: 'Dark humour',
	misunderstanding: 'Misunderstanding',
	seemingly_supernatural: 'Seemingly supernatural'
};
