// Package store is the persistence layer: every SQL statement lives here.
package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/isensehostility/whattheclue/internal/gametime"
)

// ErrNotFound is returned when a requested row does not exist.
var ErrNotFound = errors.New("not found")

// DBTX is satisfied by both a pool and a transaction.
type DBTX interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Store wraps the connection pool.
type Store struct {
	Pool *pgxpool.Pool
	*Queries
}

// Queries runs statements against a pool or a transaction.
type Queries struct {
	db DBTX
}

// New creates a Store.
func New(pool *pgxpool.Pool) *Store {
	return &Store{Pool: pool, Queries: &Queries{db: pool}}
}

// Tx runs fn in a transaction.
func (s *Store) Tx(ctx context.Context, fn func(q *Queries) error) error {
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if err := fn(&Queries{db: tx}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func notFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func dateArg(d gametime.Date) time.Time { return d.Time() }

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

// ---------------------------------------------------------------------------
// Domain types
// ---------------------------------------------------------------------------

// Player is a gameplay identity.
type Player struct {
	ID         string
	Kind       string
	GuestAlias *string
	CreatedAt  time.Time
}

// User is a registered account.
type User struct {
	ID              string
	PlayerID        string
	Username        string
	Email           string
	PasswordHash    string
	Role            string
	EmailVerifiedAt *time.Time
	CreatedAt       time.Time
}

// Session is a resolved server-side session.
type Session struct {
	PlayerID   string
	PlayerKind string
	GuestAlias *string
	User       *User
	ExpiresAt  time.Time
	LastSeenAt time.Time
}

// Fragment is one hidden paragraph of a solution with its evaluation data.
type Fragment struct {
	ID            string   `json:"id"`
	Position      int      `json:"position"`
	Body          string   `json:"body"`
	RequiredFacts []string `json:"required_facts"`
	OptionalFacts []string `json:"optional_facts"`
	Criteria      string   `json:"criteria"`
}

// Mystery is the full internal representation, including the solution.
type Mystery struct {
	ID              string          `json:"id"`
	Kind            string          `json:"kind"`
	Status          string          `json:"status"`
	Source          string          `json:"source"`
	Title           string          `json:"title"`
	Story           string          `json:"story"`
	Question        string          `json:"question"`
	Difficulty      int             `json:"difficulty"`
	Category        string          `json:"category"`
	PremiseSummary  string          `json:"premise_summary"`
	Language        string          `json:"language"`
	Locked          bool            `json:"locked"`
	Generation      json.RawMessage `json:"generation"`
	Quality         json.RawMessage `json:"quality"`
	RejectionReason *string         `json:"rejection_reason"`
	CreatedAt       time.Time       `json:"created_at"`
	UpdatedAt       time.Time       `json:"updated_at"`
	ApprovedAt      *time.Time      `json:"approved_at"`
	Fragments       []Fragment      `json:"fragments"`
	// Scheduling info (nil when unscheduled).
	GameDate *gametime.Date `json:"-"`
	Number   *int           `json:"number"`
}

// PublicMystery is what any player may see before solving.
type PublicMystery struct {
	ID            string
	Kind          string
	Number        int
	GameDate      gametime.Date
	Title         string
	Story         string
	Question      string
	Difficulty    int
	FragmentCount int
}

// Attempt is a player's play-through of one mystery.
type Attempt struct {
	ID                string
	PlayerID          string
	MysteryID         string
	Status            string
	GuessCount        int
	FragmentTotal     int
	StartedAt         time.Time
	StartedGameDate   gametime.Date
	CompletedAt       *time.Time
	CompletedGameDate *gametime.Date
	Official          bool
}

// Attempt statuses.
const (
	StatusInProgress = "in_progress"
	StatusSolved     = "solved"
	StatusGaveUp     = "gave_up"
)

// Guess outcomes.
const (
	OutcomeDiscovered = "discovered"
	OutcomeNone       = "none"
	OutcomeAlready    = "already"
	// OutcomeWarm: nothing uncovered, but the guess is on the right track for a
	// part the player has not uncovered yet.
	OutcomeWarm = "warm"
)

// Guess is one accepted (charged) guess.
type Guess struct {
	ID       string
	Seq      int
	Body     string
	Outcome  string
	Revealed int
	// Answer is the referee's answer to the guess ("yes", "no" or
	// "irrelevant"), and empty when it cannot be answered with yes or no.
	Answer    string
	CreatedAt time.Time
}

// Discovered is a fragment a player has uncovered.
type Discovered struct {
	FragmentID string
	Position   int
	Body       string
	GuessSeq   int
}

// NotFound converts pgx's "no rows" error into ErrNotFound.
func NotFound(err error) error { return notFound(err) }
