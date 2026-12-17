package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/isensehostility/whattheclue/internal/gametime"
)

// CreateGuestPlayer inserts a new anonymous player.
func (q *Queries) CreateGuestPlayer(ctx context.Context, ipHash string) (*Player, error) {
	p := &Player{Kind: "guest"}
	err := q.db.QueryRow(ctx,
		`INSERT INTO players (kind, created_ip_hash) VALUES ('guest', NULLIF($1, '')) RETURNING id, created_at`,
		ipHash).Scan(&p.ID, &p.CreatedAt)
	return p, err
}

// CreateSession stores a session for the hashed token.
func (q *Queries) CreateSession(ctx context.Context, tokenHash []byte, playerID string, userID *string, expires time.Time) error {
	_, err := q.db.Exec(ctx,
		`INSERT INTO sessions (token_hash, player_id, user_id, expires_at) VALUES ($1, $2, $3, $4)`,
		tokenHash, playerID, userID, expires)
	return err
}

// GetSession resolves a hashed token to its player and (optionally) user.
func (q *Queries) GetSession(ctx context.Context, tokenHash []byte, now time.Time) (*Session, error) {
	s := &Session{}
	var (
		uid, uname, email, role *string
		verified                *time.Time
		ucreated                *time.Time
	)
	err := q.db.QueryRow(ctx, `
		SELECT s.player_id, p.kind, p.guest_alias, s.expires_at, s.last_seen_at,
		       u.id, u.username, u.email, u.role, u.email_verified_at, u.created_at
		FROM sessions s
		JOIN players p ON p.id = s.player_id
		LEFT JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = $1 AND s.expires_at > $2`, tokenHash, now).
		Scan(&s.PlayerID, &s.PlayerKind, &s.GuestAlias, &s.ExpiresAt, &s.LastSeenAt,
			&uid, &uname, &email, &role, &verified, &ucreated)
	if err != nil {
		return nil, notFound(err)
	}
	if uid != nil {
		s.User = &User{ID: *uid, PlayerID: s.PlayerID, Username: *uname, Email: *email, Role: *role, EmailVerifiedAt: verified, CreatedAt: *ucreated}
	}
	return s, nil
}

// TouchSession slides the session expiry and records activity.
func (q *Queries) TouchSession(ctx context.Context, tokenHash []byte, playerID string, now, expires time.Time) error {
	if _, err := q.db.Exec(ctx, `UPDATE sessions SET last_seen_at = $2, expires_at = $3 WHERE token_hash = $1`, tokenHash, now, expires); err != nil {
		return err
	}
	_, err := q.db.Exec(ctx, `UPDATE players SET last_seen_at = $2 WHERE id = $1`, playerID, now)
	return err
}

// DeleteSession removes one session.
func (q *Queries) DeleteSession(ctx context.Context, tokenHash []byte) error {
	_, err := q.db.Exec(ctx, `DELETE FROM sessions WHERE token_hash = $1`, tokenHash)
	return err
}

// DeleteUserSessions removes every session of a user except the one with keepHash (may be nil).
func (q *Queries) DeleteUserSessions(ctx context.Context, userID string, keepHash []byte) error {
	_, err := q.db.Exec(ctx, `DELETE FROM sessions WHERE user_id = $1 AND ($2::bytea IS NULL OR token_hash <> $2)`, userID, keepHash)
	return err
}

// DeleteExpiredSessions purges expired sessions and tokens.
func (q *Queries) DeleteExpiredSessions(ctx context.Context, now time.Time) (int64, error) {
	tag, err := q.db.Exec(ctx, `DELETE FROM sessions WHERE expires_at <= $1`, now)
	if err != nil {
		return 0, err
	}
	_, err = q.db.Exec(ctx, `DELETE FROM auth_tokens WHERE expires_at <= $1 OR used_at IS NOT NULL AND used_at < $1::timestamptz - interval '1 day'`, now)
	return tag.RowsAffected(), err
}

// DeleteStaleGuests removes guests that never played and have been idle for
// two days, and guests idle beyond the retention period.
func (q *Queries) DeleteStaleGuests(ctx context.Context, now time.Time, retentionDays int) (int64, error) {
	tag, err := q.db.Exec(ctx, `
		DELETE FROM players p
		WHERE p.kind = 'guest' AND (
		    (p.last_seen_at < $1::timestamptz - interval '2 days' AND NOT EXISTS (SELECT 1 FROM attempts a WHERE a.player_id = p.id))
		    OR p.last_seen_at < $1::timestamptz - make_interval(days => $2)
		)`, now, retentionDays)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

const userCols = `id, player_id, username, email, password_hash, role, email_verified_at, created_at`

func scanUser(row pgx.Row) (*User, error) {
	u := &User{}
	if err := row.Scan(&u.ID, &u.PlayerID, &u.Username, &u.Email, &u.PasswordHash, &u.Role, &u.EmailVerifiedAt, &u.CreatedAt); err != nil {
		return nil, notFound(err)
	}
	return u, nil
}

// CreateUser turns the given player into a registered account.
func (q *Queries) CreateUser(ctx context.Context, playerID, username, email, passwordHash, role string, verified bool, now time.Time) (*User, error) {
	var verifiedAt *time.Time
	if verified {
		verifiedAt = &now
	}
	u, err := scanUser(q.db.QueryRow(ctx, `
		INSERT INTO users (player_id, username, email, password_hash, role, email_verified_at)
		VALUES ($1, $2, $3, $4, $5, $6) RETURNING `+userCols, playerID, username, email, passwordHash, role, verifiedAt))
	if err != nil {
		return nil, err
	}
	if _, err := q.db.Exec(ctx, `UPDATE players SET kind = 'user', guest_alias = NULL WHERE id = $1`, playerID); err != nil {
		return nil, err
	}
	return u, nil
}

// GetUserByLogin finds a user by username or email (case-insensitive).
func (q *Queries) GetUserByLogin(ctx context.Context, login string) (*User, error) {
	return scanUser(q.db.QueryRow(ctx,
		`SELECT `+userCols+` FROM users WHERE lower(username) = lower($1) OR lower(email) = lower($1) LIMIT 1`, login))
}

// GetUserByEmail finds a user by email.
func (q *Queries) GetUserByEmail(ctx context.Context, email string) (*User, error) {
	return scanUser(q.db.QueryRow(ctx, `SELECT `+userCols+` FROM users WHERE lower(email) = lower($1)`, email))
}

// GetUserByID loads a user.
func (q *Queries) GetUserByID(ctx context.Context, id string) (*User, error) {
	return scanUser(q.db.QueryRow(ctx, `SELECT `+userCols+` FROM users WHERE id = $1`, id))
}

// UsernameTaken reports whether a username is in use by an account.
func (q *Queries) UsernameTaken(ctx context.Context, username string) (bool, error) {
	var exists bool
	err := q.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE lower(username) = lower($1))`, username).Scan(&exists)
	return exists, err
}

// UpdatePassword sets a new password hash.
func (q *Queries) UpdatePassword(ctx context.Context, userID, hash string, now time.Time) error {
	_, err := q.db.Exec(ctx, `UPDATE users SET password_hash = $2, password_changed_at = $3 WHERE id = $1`, userID, hash, now)
	return err
}

// SetEmailVerified marks the user's email as verified.
func (q *Queries) SetEmailVerified(ctx context.Context, userID string, now time.Time) error {
	_, err := q.db.Exec(ctx, `UPDATE users SET email_verified_at = COALESCE(email_verified_at, $2) WHERE id = $1`, userID, now)
	return err
}

// SetUserRole changes a user's role.
func (q *Queries) SetUserRole(ctx context.Context, userID, role string) error {
	_, err := q.db.Exec(ctx, `UPDATE users SET role = $2 WHERE id = $1`, userID, role)
	return err
}

// CountAdmins returns the number of administrator accounts.
func (q *Queries) CountAdmins(ctx context.Context) (int, error) {
	var n int
	err := q.db.QueryRow(ctx, `SELECT count(*) FROM users WHERE role = 'admin'`).Scan(&n)
	return n, err
}

// DeletePlayer removes a player and, by cascade, its account, sessions, attempts and leaderboard entries.
func (q *Queries) DeletePlayer(ctx context.Context, playerID string) error {
	_, err := q.db.Exec(ctx, `DELETE FROM players WHERE id = $1`, playerID)
	return err
}

// SetGuestAlias sets or clears the public alias of a guest player.
func (q *Queries) SetGuestAlias(ctx context.Context, playerID string, alias *string) error {
	_, err := q.db.Exec(ctx, `UPDATE players SET guest_alias = $2 WHERE id = $1 AND kind = 'guest'`, playerID, alias)
	return err
}

// CreateAuthToken stores a hashed single-use token, replacing older ones of the same purpose.
func (q *Queries) CreateAuthToken(ctx context.Context, tokenHash []byte, userID, purpose string, expires time.Time) error {
	if _, err := q.db.Exec(ctx, `DELETE FROM auth_tokens WHERE user_id = $1 AND purpose = $2`, userID, purpose); err != nil {
		return err
	}
	_, err := q.db.Exec(ctx, `INSERT INTO auth_tokens (token_hash, user_id, purpose, expires_at) VALUES ($1, $2, $3, $4)`,
		tokenHash, userID, purpose, expires)
	return err
}

// ConsumeAuthToken atomically marks a token used and returns its user.
func (q *Queries) ConsumeAuthToken(ctx context.Context, tokenHash []byte, purpose string, now time.Time) (string, error) {
	var userID string
	err := q.db.QueryRow(ctx, `
		UPDATE auth_tokens SET used_at = $3
		WHERE token_hash = $1 AND purpose = $2 AND used_at IS NULL AND expires_at > $3
		RETURNING user_id`, tokenHash, purpose, now).Scan(&userID)
	return userID, notFound(err)
}

// MergeGuestIntoAccount moves a guest's progress into an existing account's
// player, conservatively: where both have an attempt on the same mystery the
// account's attempt wins and the guest's is discarded. It returns the number
// of attempts moved.
func (q *Queries) MergeGuestIntoAccount(ctx context.Context, guestID, accountPlayerID, username string, today gametime.Date) (int64, error) {
	if guestID == accountPlayerID {
		return 0, nil
	}
	// Lock both players in a stable order so concurrent logins cannot deadlock.
	if _, err := q.db.Exec(ctx, `SELECT id FROM players WHERE id IN ($1, $2) ORDER BY id FOR UPDATE`, guestID, accountPlayerID); err != nil {
		return 0, err
	}
	// Leaderboard rows of the guest that would collide with the account are dropped
	// together with the discarded attempts (cascade); the rest move along.
	if _, err := q.db.Exec(ctx, `
		DELETE FROM attempts g USING attempts a
		WHERE g.player_id = $1 AND a.player_id = $2 AND a.mystery_id = g.mystery_id`, guestID, accountPlayerID); err != nil {
		return 0, err
	}
	tag, err := q.db.Exec(ctx, `UPDATE attempts SET player_id = $2 WHERE player_id = $1`, guestID, accountPlayerID)
	if err != nil {
		return 0, err
	}
	// Past (frozen) leaderboard rows keep their published name; today's row is
	// relabelled as the registered account.
	if _, err := q.db.Exec(ctx, `
		UPDATE leaderboard_entries SET player_id = $2,
		    display_name = CASE WHEN game_date = $4 THEN $3 ELSE display_name END,
		    is_guest = CASE WHEN game_date = $4 THEN false ELSE is_guest END
		WHERE player_id = $1`, guestID, accountPlayerID, username, dateArg(today)); err != nil {
		return 0, err
	}
	if err := q.EnsureUserLeaderboardEntry(ctx, accountPlayerID, username, today); err != nil {
		return 0, err
	}
	if _, err := q.db.Exec(ctx, `DELETE FROM players WHERE id = $1 AND kind = 'guest'`, guestID); err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// EnsureUserLeaderboardEntry publishes today's official solve of a registered
// player if it is not on the leaderboard yet, and relabels an existing guest row.
func (q *Queries) EnsureUserLeaderboardEntry(ctx context.Context, playerID, username string, today gametime.Date) error {
	_, err := q.db.Exec(ctx, `
		INSERT INTO leaderboard_entries (game_date, player_id, attempt_id, score, completed_at, display_name, is_guest)
		SELECT a.completed_game_date, a.player_id, a.id, a.guess_count, a.completed_at, $2, false
		FROM attempts a
		JOIN daily_assignments d ON d.mystery_id = a.mystery_id AND d.game_date = a.completed_game_date
		WHERE a.player_id = $1 AND a.official AND a.completed_game_date = $3
		ON CONFLICT (game_date, player_id) DO UPDATE SET display_name = EXCLUDED.display_name, is_guest = false`,
		playerID, username, dateArg(today))
	return err
}

// UpdatePasswordHashOnly replaces the stored hash without recording a password
// change (used to upgrade hash parameters on sign-in).
func (q *Queries) UpdatePasswordHashOnly(ctx context.Context, userID, hash string) error {
	_, err := q.db.Exec(ctx, `UPDATE users SET password_hash = $2 WHERE id = $1`, userID, hash)
	return err
}
