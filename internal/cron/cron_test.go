package cron

import (
	"testing"
	"time"
)

func TestParseAndMatch(t *testing.T) {
	tests := []struct {
		name  string
		expr  string
		time  string
		match bool
	}{
		{"every minute", "* * * * *", "2026-01-15T10:30:00Z", true},
		{"specific minute", "30 * * * *", "2026-01-15T10:30:00Z", true},
		{"wrong minute", "15 * * * *", "2026-01-15T10:30:00Z", false},
		{"hour and minute", "0 2 * * *", "2026-01-15T02:00:00Z", true},
		{"hour and minute miss", "0 2 * * *", "2026-01-15T03:00:00Z", false},
		{"weekday", "0 0 * * 1", "2026-01-19T00:00:00Z", true},       // Monday
		{"weekday miss", "0 0 * * 1", "2026-01-20T00:00:00Z", false}, // Tuesday
		{"dom", "0 0 15 * *", "2026-01-15T00:00:00Z", true},
		{"dom miss", "0 0 15 * *", "2026-01-16T00:00:00Z", false},
		{"month", "0 0 1 3 *", "2026-03-01T00:00:00Z", true},
		{"month miss", "0 0 1 3 *", "2026-04-01T00:00:00Z", false},
		{"range", "0-5 * * * *", "2026-01-15T10:03:00Z", true},
		{"range miss", "0-5 * * * *", "2026-01-15T10:06:00Z", false},
		{"step", "*/15 * * * *", "2026-01-15T10:30:00Z", true},
		{"step miss", "*/15 * * * *", "2026-01-15T10:31:00Z", false},
		{"range step", "0 9-17/2 * * *", "2026-01-15T11:00:00Z", true},
		{"range step last", "0 9-17/2 * * *", "2026-01-15T17:00:00Z", true},
		{"range step between", "0 9-17/2 * * *", "2026-01-15T10:00:00Z", false},
		{"range step after", "0 9-17/2 * * *", "2026-01-15T19:00:00Z", false},
		{"range step in a list", "0 1,9-17/4 * * *", "2026-01-15T13:00:00Z", true},
		{"range step to sunday as 7", "0 0 * * 5-7/2", "2026-01-18T00:00:00Z", true},
		{"step from a value", "0 9/4 * * *", "2026-01-15T21:00:00Z", true},
		{"list", "0,15,30,45 * * * *", "2026-01-15T10:45:00Z", true},
		{"list miss", "0,15,30,45 * * * *", "2026-01-15T10:20:00Z", false},
		{"complex", "30 2 * * 1-5", "2026-01-20T02:30:00Z", true},               // Tuesday
		{"complex miss weekend", "30 2 * * 1-5", "2026-01-18T02:30:00Z", false}, // Sunday
		{"sunday as 7", "0 0 * * 7", "2026-01-18T00:00:00Z", true},              // Sunday
		{"sunday as 0", "0 0 * * 0", "2026-01-18T00:00:00Z", true},              // Sunday
		{"sunday 7 miss monday", "0 0 * * 7", "2026-01-19T00:00:00Z", false},    // Monday
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			expr, err := Parse(tt.expr)
			if err != nil {
				t.Fatalf("parse %q: %v", tt.expr, err)
			}
			ts, _ := time.Parse(time.RFC3339, tt.time)
			got := expr.Matches(ts)
			if got != tt.match {
				t.Fatalf("Matches(%s) = %v, want %v", tt.time, got, tt.match)
			}
		})
	}
}

func TestParseErrors(t *testing.T) {
	bad := []string{
		"",
		"* * *",
		"* * * * * *",
		"60 * * * *",
		"-1 * * * *",
		"* 24 * * *",
		"* * 0 * *",
		"* * * 13 *",
		"* * * * 8",
		"abc * * * *",
		"*/0 * * * *",
		"0-5/0 * * * *",
		"5-1/2 * * * *",
		"0-60/2 * * * *",
		"1-5/2/2 * * * *",
		"-5/2 * * * *",
	}
	for _, expr := range bad {
		t.Run(expr, func(t *testing.T) {
			_, err := Parse(expr)
			if err == nil {
				t.Fatalf("expected error for %q", expr)
			}
		})
	}
}
