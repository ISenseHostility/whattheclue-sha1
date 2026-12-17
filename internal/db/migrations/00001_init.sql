-- +goose Up
-- +goose StatementBegin

-- Gameplay identities. Every visitor gets one (kind = guest); an account owns exactly one.
CREATE TABLE players (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    kind            text NOT NULL DEFAULT 'guest' CHECK (kind IN ('guest', 'user')),
    guest_alias     text CHECK (guest_alias IS NULL OR char_length(guest_alias) BETWEEN 3 AND 20),
    created_ip_hash text,
    created_at      timestamptz NOT NULL DEFAULT now(),
    last_seen_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX players_guest_last_seen ON players (last_seen_at) WHERE kind = 'guest';

CREATE TABLE users (
    id                  uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    player_id           uuid NOT NULL UNIQUE REFERENCES players (id) ON DELETE CASCADE,
    username            text NOT NULL CHECK (char_length(username) BETWEEN 3 AND 20),
    email               text NOT NULL CHECK (char_length(email) BETWEEN 3 AND 254),
    password_hash       text NOT NULL,
    role                text NOT NULL DEFAULT 'user' CHECK (role IN ('user', 'admin')),
    email_verified_at   timestamptz,
    password_changed_at timestamptz NOT NULL DEFAULT now(),
    created_at          timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX users_username_lower ON users (lower(username));
CREATE UNIQUE INDEX users_email_lower ON users (lower(email));

-- Server-side sessions. Only a SHA-256 hash of the cookie token is stored.
CREATE TABLE sessions (
    token_hash   bytea PRIMARY KEY,
    player_id    uuid NOT NULL REFERENCES players (id) ON DELETE CASCADE,
    user_id      uuid REFERENCES users (id) ON DELETE CASCADE,
    created_at   timestamptz NOT NULL DEFAULT now(),
    last_seen_at timestamptz NOT NULL DEFAULT now(),
    expires_at   timestamptz NOT NULL
);
CREATE INDEX sessions_player ON sessions (player_id);
CREATE INDEX sessions_user ON sessions (user_id) WHERE user_id IS NOT NULL;
CREATE INDEX sessions_expires ON sessions (expires_at);

-- Single-use, hashed tokens for password reset and email verification.
CREATE TABLE auth_tokens (
    token_hash bytea PRIMARY KEY,
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    purpose    text NOT NULL CHECK (purpose IN ('password_reset', 'email_verify')),
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    used_at    timestamptz
);
CREATE INDEX auth_tokens_user ON auth_tokens (user_id, purpose);

CREATE TABLE mysteries (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    kind             text NOT NULL DEFAULT 'daily' CHECK (kind IN ('daily', 'tutorial')),
    status           text NOT NULL CHECK (status IN ('pending_review', 'approved', 'rejected')),
    source           text NOT NULL CHECK (source IN ('seed', 'ai', 'manual')),
    title            text NOT NULL CHECK (char_length(title) BETWEEN 2 AND 120),
    story            text NOT NULL CHECK (char_length(story) BETWEEN 20 AND 1200),
    question         text NOT NULL CHECK (char_length(question) BETWEEN 2 AND 200),
    difficulty       smallint NOT NULL CHECK (difficulty BETWEEN 1 AND 5),
    category         text NOT NULL,
    premise_summary  text NOT NULL DEFAULT '',
    language         text NOT NULL DEFAULT 'en',
    locked           boolean NOT NULL DEFAULT false,
    generation       jsonb NOT NULL DEFAULT '{}'::jsonb,
    quality          jsonb NOT NULL DEFAULT '{}'::jsonb,
    rejection_reason text,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    approved_at      timestamptz,
    approved_by      uuid REFERENCES users (id) ON DELETE SET NULL
);
-- Titles are unique among everything that could ever be played.
CREATE UNIQUE INDEX mysteries_title_lower ON mysteries (lower(title)) WHERE status <> 'rejected';
CREATE UNIQUE INDEX mysteries_single_tutorial ON mysteries (kind) WHERE kind = 'tutorial';
CREATE INDEX mysteries_status ON mysteries (status, created_at);

CREATE TABLE mystery_fragments (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    mystery_id     uuid NOT NULL REFERENCES mysteries (id) ON DELETE CASCADE,
    position       smallint NOT NULL CHECK (position BETWEEN 1 AND 6),
    body           text NOT NULL CHECK (char_length(body) BETWEEN 10 AND 1200),
    required_facts jsonb NOT NULL CHECK (jsonb_typeof(required_facts) = 'array' AND jsonb_array_length(required_facts) > 0),
    optional_facts jsonb NOT NULL DEFAULT '[]'::jsonb CHECK (jsonb_typeof(optional_facts) = 'array'),
    criteria       text NOT NULL DEFAULT '',
    UNIQUE (mystery_id, position)
);

-- Exactly one mystery per game date, and a mystery is used at most once.
CREATE TABLE daily_assignments (
    game_date   date PRIMARY KEY,
    mystery_id  uuid NOT NULL UNIQUE REFERENCES mysteries (id) ON DELETE RESTRICT,
    number      integer NOT NULL UNIQUE CHECK (number > 0),
    assigned_at timestamptz NOT NULL DEFAULT now(),
    assigned_by uuid REFERENCES users (id) ON DELETE SET NULL
);

CREATE TABLE attempts (
    id                  uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    player_id           uuid NOT NULL REFERENCES players (id) ON DELETE CASCADE,
    mystery_id          uuid NOT NULL REFERENCES mysteries (id) ON DELETE RESTRICT,
    status              text NOT NULL DEFAULT 'in_progress' CHECK (status IN ('in_progress', 'solved', 'gave_up')),
    guess_count         integer NOT NULL DEFAULT 0 CHECK (guess_count >= 0),
    fragment_total      smallint NOT NULL CHECK (fragment_total BETWEEN 1 AND 6),
    started_at          timestamptz NOT NULL DEFAULT now(),
    started_game_date   date NOT NULL,
    completed_at        timestamptz,
    completed_game_date date,
    -- true only when solved on the mystery's own publication date
    official            boolean NOT NULL DEFAULT false,
    UNIQUE (player_id, mystery_id),
    CHECK ((status = 'in_progress') = (completed_at IS NULL)),
    CHECK ((completed_at IS NULL) = (completed_game_date IS NULL)),
    CHECK (NOT official OR status = 'solved'),
    CHECK (status <> 'solved' OR guess_count > 0)
);
CREATE INDEX attempts_player_status ON attempts (player_id, status);
CREATE INDEX attempts_player_official ON attempts (player_id, completed_game_date) WHERE official;

CREATE TABLE guesses (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    attempt_id      uuid NOT NULL REFERENCES attempts (id) ON DELETE CASCADE,
    seq             integer NOT NULL CHECK (seq > 0),
    body            text NOT NULL,
    idempotency_key text NOT NULL CHECK (char_length(idempotency_key) BETWEEN 8 AND 80),
    outcome         text NOT NULL CHECK (outcome IN ('discovered', 'none', 'already')),
    revealed        smallint NOT NULL DEFAULT 0 CHECK (revealed >= 0),
    created_at      timestamptz NOT NULL DEFAULT now(),
    UNIQUE (attempt_id, seq),
    UNIQUE (attempt_id, idempotency_key),
    CHECK ((outcome = 'discovered') = (revealed > 0))
);

CREATE TABLE discovered_fragments (
    attempt_id    uuid NOT NULL REFERENCES attempts (id) ON DELETE CASCADE,
    fragment_id   uuid NOT NULL REFERENCES mystery_fragments (id) ON DELETE RESTRICT,
    guess_id      uuid NOT NULL REFERENCES guesses (id) ON DELETE CASCADE,
    discovered_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (attempt_id, fragment_id)
);

-- Public daily leaderboard: one row per player per game date, only for official solves.
CREATE TABLE leaderboard_entries (
    game_date    date NOT NULL REFERENCES daily_assignments (game_date) ON DELETE RESTRICT,
    player_id    uuid NOT NULL REFERENCES players (id) ON DELETE CASCADE,
    attempt_id   uuid NOT NULL UNIQUE REFERENCES attempts (id) ON DELETE CASCADE,
    score        integer NOT NULL CHECK (score > 0),
    completed_at timestamptz NOT NULL,
    display_name text NOT NULL CHECK (char_length(display_name) BETWEEN 3 AND 20),
    is_guest     boolean NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (game_date, player_id)
);
CREATE INDEX leaderboard_rank ON leaderboard_entries (game_date, score, completed_at);

-- Cached, player-independent evaluation verdicts: same mystery + same guess text
-- always yields the same judgment and costs one AI request.
CREATE TABLE guess_evaluations (
    mystery_id        uuid NOT NULL REFERENCES mysteries (id) ON DELETE CASCADE,
    guess_hash        bytea NOT NULL,
    evaluator_version text NOT NULL,
    result            jsonb NOT NULL,
    model             text NOT NULL,
    created_at        timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (mystery_id, guess_hash, evaluator_version)
);

CREATE TABLE generation_jobs (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    status            text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'running', 'succeeded', 'failed', 'cancelled')),
    trigger           text NOT NULL CHECK (trigger IN ('buffer', 'admin', 'revise')),
    category          text,
    instructions      text,
    source_mystery_id uuid REFERENCES mysteries (id) ON DELETE SET NULL,
    attempts          integer NOT NULL DEFAULT 0,
    max_attempts      integer NOT NULL DEFAULT 3,
    run_after         timestamptz NOT NULL DEFAULT now(),
    lease_until       timestamptz,
    worker_id         text,
    last_error        text,
    outcome           text,
    result_mystery_id uuid REFERENCES mysteries (id) ON DELETE SET NULL,
    requested_by      uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at        timestamptz NOT NULL DEFAULT now(),
    started_at        timestamptz,
    finished_at       timestamptz
);
CREATE INDEX generation_jobs_claim ON generation_jobs (run_after) WHERE status IN ('queued', 'running');
CREATE INDEX generation_jobs_created ON generation_jobs (created_at DESC);

CREATE TABLE mystery_reviews (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    mystery_id     uuid NOT NULL REFERENCES mysteries (id) ON DELETE CASCADE,
    job_id         uuid REFERENCES generation_jobs (id) ON DELETE SET NULL,
    round          integer NOT NULL DEFAULT 1,
    stage          text NOT NULL CHECK (stage IN ('blind_solve', 'critique', 'admin')),
    verdict        text,
    details        jsonb NOT NULL DEFAULT '{}'::jsonb,
    model          text,
    prompt_version text,
    created_at     timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX mystery_reviews_mystery ON mystery_reviews (mystery_id, created_at);

-- One row per AI API request (including failed ones).
CREATE TABLE ai_usage (
    id                 bigserial PRIMARY KEY,
    created_at         timestamptz NOT NULL DEFAULT now(),
    usage_date         date NOT NULL,
    provider           text NOT NULL,
    purpose            text NOT NULL,
    model              text NOT NULL,
    effort             text NOT NULL DEFAULT '',
    input_tokens       bigint NOT NULL DEFAULT 0,
    output_tokens      bigint NOT NULL DEFAULT 0,
    thinking_tokens    bigint NOT NULL DEFAULT 0,
    cache_write_tokens bigint NOT NULL DEFAULT 0,
    cache_read_tokens  bigint NOT NULL DEFAULT 0,
    cost_usd           numeric(14, 8) NOT NULL DEFAULT 0,
    latency_ms         integer NOT NULL DEFAULT 0,
    success            boolean NOT NULL,
    error_kind         text NOT NULL DEFAULT '',
    http_status        integer NOT NULL DEFAULT 0,
    request_id         text NOT NULL DEFAULT '',
    is_fallback        boolean NOT NULL DEFAULT false,
    job_id             uuid,
    mystery_id         uuid
);
CREATE INDEX ai_usage_date ON ai_usage (usage_date, purpose);
CREATE INDEX ai_usage_created ON ai_usage (created_at);
CREATE INDEX ai_usage_job ON ai_usage (job_id) WHERE job_id IS NOT NULL;

CREATE TABLE admin_audit_events (
    id            bigserial PRIMARY KEY,
    created_at    timestamptz NOT NULL DEFAULT now(),
    actor_user_id uuid REFERENCES users (id) ON DELETE SET NULL,
    actor_name    text NOT NULL,
    action        text NOT NULL,
    target_type   text NOT NULL DEFAULT '',
    target_id     text NOT NULL DEFAULT '',
    details       jsonb NOT NULL DEFAULT '{}'::jsonb
);
CREATE INDEX admin_audit_created ON admin_audit_events (created_at DESC);

CREATE TABLE scheduler_state (
    name        text PRIMARY KEY,
    last_run_at timestamptz,
    last_ok_at  timestamptz,
    last_error  text NOT NULL DEFAULT '',
    instance    text NOT NULL DEFAULT ''
);

CREATE TABLE app_meta (
    key   text PRIMARY KEY,
    value text NOT NULL
);

-- Published mysteries are immutable. The scheduler sets locked = true once the
-- game date arrives; from then on the content, its fragments and its date
-- assignment can no longer be changed or removed.
CREATE FUNCTION wtc_guard_mystery() RETURNS trigger AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        IF OLD.locked THEN
            RAISE EXCEPTION 'mystery % is published and cannot be deleted', OLD.id USING ERRCODE = 'check_violation';
        END IF;
        RETURN OLD;
    END IF;
    IF OLD.locked AND (
        NEW.locked IS DISTINCT FROM OLD.locked OR NEW.kind IS DISTINCT FROM OLD.kind OR
        NEW.status IS DISTINCT FROM OLD.status OR NEW.title IS DISTINCT FROM OLD.title OR
        NEW.story IS DISTINCT FROM OLD.story OR NEW.question IS DISTINCT FROM OLD.question OR
        NEW.difficulty IS DISTINCT FROM OLD.difficulty OR NEW.category IS DISTINCT FROM OLD.category OR
        NEW.language IS DISTINCT FROM OLD.language
    ) THEN
        RAISE EXCEPTION 'mystery % is published and cannot be modified', OLD.id USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER mysteries_guard BEFORE UPDATE OR DELETE ON mysteries
    FOR EACH ROW EXECUTE FUNCTION wtc_guard_mystery();

CREATE FUNCTION wtc_guard_fragment() RETURNS trigger AS $$
DECLARE
    mid uuid;
BEGIN
    IF TG_OP = 'INSERT' THEN mid := NEW.mystery_id; ELSE mid := OLD.mystery_id; END IF;
    IF EXISTS (SELECT 1 FROM mysteries WHERE id = mid AND locked) THEN
        RAISE EXCEPTION 'fragments of published mystery % cannot be changed', mid USING ERRCODE = 'check_violation';
    END IF;
    IF TG_OP = 'DELETE' THEN RETURN OLD; END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER mystery_fragments_guard BEFORE INSERT OR UPDATE OR DELETE ON mystery_fragments
    FOR EACH ROW EXECUTE FUNCTION wtc_guard_fragment();

CREATE FUNCTION wtc_guard_assignment() RETURNS trigger AS $$
BEGIN
    IF EXISTS (SELECT 1 FROM mysteries WHERE id = OLD.mystery_id AND locked) THEN
        RAISE EXCEPTION 'the assignment for % is published and cannot be changed', OLD.game_date USING ERRCODE = 'check_violation';
    END IF;
    IF TG_OP = 'DELETE' THEN RETURN OLD; END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER daily_assignments_guard BEFORE UPDATE OR DELETE ON daily_assignments
    FOR EACH ROW EXECUTE FUNCTION wtc_guard_assignment();

-- Only approved daily mysteries may be scheduled.
CREATE FUNCTION wtc_check_assignment() RETURNS trigger AS $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM mysteries WHERE id = NEW.mystery_id AND status = 'approved' AND kind = 'daily') THEN
        RAISE EXCEPTION 'only approved daily mysteries can be scheduled' USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER daily_assignments_check BEFORE INSERT OR UPDATE ON daily_assignments
    FOR EACH ROW EXECUTE FUNCTION wtc_check_assignment();

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS app_meta, scheduler_state, admin_audit_events, ai_usage, mystery_reviews, generation_jobs,
    guess_evaluations, leaderboard_entries, discovered_fragments, guesses, attempts, daily_assignments,
    mystery_fragments, mysteries, auth_tokens, sessions, users, players CASCADE;
DROP FUNCTION IF EXISTS wtc_guard_mystery, wtc_guard_fragment, wtc_guard_assignment, wtc_check_assignment;
-- +goose StatementEnd
