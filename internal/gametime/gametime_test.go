package gametime

import (
	"testing"
	"time"
)

func ams(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Amsterdam")
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func TestDateArithmetic(t *testing.T) {
	d := MustParse("2026-02-27")
	if got := d.AddDays(2).String(); got != "2026-03-01" {
		t.Errorf("AddDays = %s", got)
	}
	if got := MustParse("2028-02-28").AddDays(1).String(); got != "2028-02-29" {
		t.Errorf("leap day = %s", got)
	}
	if got := MustParse("2026-03-01").DaysSince(d); got != 2 {
		t.Errorf("DaysSince = %d", got)
	}
	if !d.Before(d.AddDays(1)) || !d.AddDays(1).After(d) || d.Before(d) {
		t.Error("ordering is wrong")
	}
	for _, bad := range []string{"", "2026-13-01", "2026-02-30", "26-02-01", "2026-2-1", "2026-02-01T00:00:00Z"} {
		if _, err := ParseDate(bad); err == nil {
			t.Errorf("ParseDate(%q) succeeded", bad)
		}
	}
}

func TestTodayFollowsTheConfiguredZoneNotUTC(t *testing.T) {
	loc := ams(t)
	// 23:30 UTC on 30 June is already 1 July in Amsterdam (UTC+2 in summer).
	clock := NewFakeClock(time.Date(2026, 6, 30, 23, 30, 0, 0, time.UTC))
	cal := Calendar{Clock: clock, Loc: loc}
	if got := cal.Today().String(); got != "2026-07-01" {
		t.Errorf("summer: today = %s, want 2026-07-01", got)
	}
	// 22:30 UTC in winter (UTC+1) is 23:30 local: still the same day.
	clock.Set(time.Date(2026, 1, 10, 22, 30, 0, 0, time.UTC))
	if got := cal.Today().String(); got != "2026-01-10" {
		t.Errorf("winter: today = %s, want 2026-01-10", got)
	}
	clock.Advance(31 * time.Minute)
	if got := cal.Today().String(); got != "2026-01-11" {
		t.Errorf("after midnight: today = %s, want 2026-01-11", got)
	}
}

func TestNextMidnightAcrossDaylightSavingChanges(t *testing.T) {
	loc := ams(t)
	cases := []struct {
		name      string
		now       time.Time
		wantLocal string
		wantHours float64
	}{
		// Clocks go forward on 29 March 2026 (02:00 -> 03:00): a 23-hour day.
		{"spring forward", time.Date(2026, 3, 29, 0, 0, 0, 0, loc), "2026-03-30 00:00", 23},
		// Clocks go back on 25 October 2026 (03:00 -> 02:00): a 25-hour day.
		{"fall back", time.Date(2026, 10, 25, 0, 0, 0, 0, loc), "2026-10-26 00:00", 25},
		{"ordinary day", time.Date(2026, 5, 5, 0, 0, 0, 0, loc), "2026-05-06 00:00", 24},
		{"one second before midnight", time.Date(2026, 5, 5, 23, 59, 59, 0, loc), "2026-05-06 00:00", 1.0 / 3600},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cal := Calendar{Clock: NewFakeClock(tc.now), Loc: loc}
			next := cal.NextMidnight()
			if got := next.In(loc).Format("2006-01-02 15:04"); got != tc.wantLocal {
				t.Errorf("next midnight = %s, want %s", got, tc.wantLocal)
			}
			if got := next.Sub(tc.now).Hours(); got < tc.wantHours-0.001 || got > tc.wantHours+0.001 {
				t.Errorf("hours until midnight = %v, want %v", got, tc.wantHours)
			}
		})
	}
}

func TestStartInIsLocalMidnight(t *testing.T) {
	loc := ams(t)
	got := MustParse("2026-07-01").StartIn(loc)
	if got.UTC().Format(time.RFC3339) != "2026-06-30T22:00:00Z" {
		t.Errorf("StartIn = %s", got.UTC().Format(time.RFC3339))
	}
}

func dates(list ...string) []Date {
	out := make([]Date, len(list))
	for i, s := range list {
		out[i] = MustParse(s)
	}
	return out
}

func TestComputeStreak(t *testing.T) {
	today := MustParse("2026-03-10")
	cases := []struct {
		name                string
		solved              []Date
		current, longest    int
		solvedToday, atRisk bool
	}{
		{"never played", nil, 0, 0, false, false},
		{"solved today only", dates("2026-03-10"), 1, 1, true, false},
		{"three in a row incl. today", dates("2026-03-08", "2026-03-09", "2026-03-10"), 3, 3, true, false},
		{"yesterday solved, today open: streak alive but at risk", dates("2026-03-08", "2026-03-09"), 2, 2, false, true},
		{"missed yesterday: streak is over", dates("2026-03-07", "2026-03-08"), 0, 2, false, false},
		{"gap in the middle", dates("2026-03-01", "2026-03-02", "2026-03-03", "2026-03-09", "2026-03-10"), 2, 3, true, false},
		{"unordered input with duplicates", dates("2026-03-10", "2026-03-09", "2026-03-09"), 2, 2, true, false},
		{"across a month boundary", dates("2026-02-27", "2026-02-28", "2026-03-01"), 0, 3, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := ComputeStreak(tc.solved, today)
			if s.Current != tc.current || s.Longest != tc.longest || s.SolvedToday != tc.solvedToday || s.AtRisk != tc.atRisk {
				t.Errorf("got %+v, want current=%d longest=%d solvedToday=%v atRisk=%v", s, tc.current, tc.longest, tc.solvedToday, tc.atRisk)
			}
		})
	}
}

func TestStreakSurvivesDaylightSavingWeekend(t *testing.T) {
	// Calendar dates, not 24-hour periods, define a streak.
	s := ComputeStreak(dates("2026-03-28", "2026-03-29", "2026-03-30"), MustParse("2026-03-30"))
	if s.Current != 3 {
		t.Errorf("current = %d, want 3", s.Current)
	}
}
