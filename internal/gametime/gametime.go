// Package gametime holds the server-authoritative calendar logic. A "game
// date" is a civil date in the configured game timezone; it is never derived
// from client input.
package gametime

import (
	"fmt"
	"sync"
	"time"
)

// Date is a civil calendar date (no time, no zone).
type Date struct {
	Year  int
	Month time.Month
	Day   int
}

// DateOf returns the civil date of t in loc.
func DateOf(t time.Time, loc *time.Location) Date {
	y, m, d := t.In(loc).Date()
	return Date{y, m, d}
}

// ParseDate parses a YYYY-MM-DD string.
func ParseDate(s string) (Date, error) {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		return Date{}, fmt.Errorf("invalid date %q", s)
	}
	return Date{t.Year(), t.Month(), t.Day()}, nil
}

// MustParse parses a date and panics on error (tests and constants only).
func MustParse(s string) Date {
	d, err := ParseDate(s)
	if err != nil {
		panic(err)
	}
	return d
}

func (d Date) String() string { return fmt.Sprintf("%04d-%02d-%02d", d.Year, int(d.Month), d.Day) }

// IsZero reports whether d is the zero date.
func (d Date) IsZero() bool { return d.Year == 0 && d.Month == 0 && d.Day == 0 }

// utc returns midnight UTC on the date; used only for day arithmetic so DST
// never affects the result.
func (d Date) utc() time.Time { return time.Date(d.Year, d.Month, d.Day, 0, 0, 0, 0, time.UTC) }

// Time returns the date as midnight UTC (the representation used for SQL date columns).
func (d Date) Time() time.Time { return d.utc() }

// FromTime converts a SQL date (midnight UTC) back to a Date.
func FromTime(t time.Time) Date { return Date{t.Year(), t.Month(), t.Day()} }

// AddDays returns the date n days later (n may be negative).
func (d Date) AddDays(n int) Date {
	t := d.utc().AddDate(0, 0, n)
	return Date{t.Year(), t.Month(), t.Day()}
}

// DaysSince returns the number of calendar days from other to d.
func (d Date) DaysSince(other Date) int {
	return int(d.utc().Sub(other.utc()).Hours() / 24)
}

// Before reports whether d is strictly earlier than other.
func (d Date) Before(other Date) bool { return d.utc().Before(other.utc()) }

// After reports whether d is strictly later than other.
func (d Date) After(other Date) bool { return d.utc().After(other.utc()) }

// StartIn returns the instant at which the date begins in loc. On days where
// midnight does not exist (rare DST rules) Go normalises to the first valid instant.
func (d Date) StartIn(loc *time.Location) time.Time {
	return time.Date(d.Year, d.Month, d.Day, 0, 0, 0, 0, loc)
}

// Clock provides the current time; tests replace it.
type Clock interface {
	Now() time.Time
}

// SystemClock is the real clock.
type SystemClock struct{}

// Now returns the current time.
func (SystemClock) Now() time.Time { return time.Now() }

// FakeClock is a manually advanced clock for tests.
type FakeClock struct {
	mu sync.Mutex
	t  time.Time
}

// NewFakeClock returns a clock fixed at t.
func NewFakeClock(t time.Time) *FakeClock { return &FakeClock{t: t} }

// Now returns the fake time.
func (f *FakeClock) Now() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.t
}

// Set moves the clock to t.
func (f *FakeClock) Set(t time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.t = t
}

// Advance moves the clock forward by d.
func (f *FakeClock) Advance(d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.t = f.t.Add(d)
}

// Calendar combines a clock with the game timezone.
type Calendar struct {
	Clock Clock
	Loc   *time.Location
}

// Now returns the current instant.
func (c Calendar) Now() time.Time { return c.Clock.Now() }

// Today returns the current game date.
func (c Calendar) Today() Date { return DateOf(c.Clock.Now(), c.Loc) }

// NextMidnight returns the instant the next game date begins.
func (c Calendar) NextMidnight() time.Time {
	return c.Today().AddDays(1).StartIn(c.Loc)
}

// Streak describes a player's daily streak, computed from the set of game
// dates on which the official daily mystery was solved.
type Streak struct {
	Current       int
	Longest       int
	LastDate      Date // most recent official solve, zero if none
	SolvedToday   bool
	AtRisk        bool // has a live streak but has not solved today's mystery yet
	longestEndsAt Date
}

// ComputeStreak derives the streak from official solve dates (any order,
// duplicates allowed). A streak stays alive through the whole of the day after
// the last solve: missing a full calendar day breaks it.
func ComputeStreak(dates []Date, today Date) Streak {
	if len(dates) == 0 {
		return Streak{}
	}
	seen := make(map[Date]bool, len(dates))
	var last Date
	for _, d := range dates {
		if d.After(today) {
			continue // defensive: never count future dates
		}
		seen[d] = true
		if last.IsZero() || d.After(last) {
			last = d
		}
	}
	if last.IsZero() {
		return Streak{}
	}
	s := Streak{LastDate: last, SolvedToday: seen[today]}
	// Longest run.
	for d := range seen {
		if seen[d.AddDays(-1)] {
			continue // not the start of a run
		}
		n := 1
		for seen[d.AddDays(n)] {
			n++
		}
		if n > s.Longest {
			s.Longest = n
			s.longestEndsAt = d.AddDays(n - 1)
		}
	}
	// Current run: must end today or yesterday.
	if gap := today.DaysSince(last); gap <= 1 {
		n := 1
		for seen[last.AddDays(-n)] {
			n++
		}
		s.Current = n
		s.AtRisk = !s.SolvedToday
	}
	return s
}
