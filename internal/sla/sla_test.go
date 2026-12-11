package sla

import "testing"

func TestFormatDuration(t *testing.T) {
	tests := []struct {
		name string
		secs int64
		want string
	}{
		{"zero", 0, "0s"},
		{"negative", -5, "0s"},
		{"seconds", 45, "45s"},
		{"minutes", 263, "4m 23s"},
		{"hours", 7500, "2h 5m"},
		{"days", 90061, "1d 1h 1m"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := FormatDuration(tt.secs)
			if got != tt.want {
				t.Errorf("FormatDuration(%v) = %v, want %v", tt.secs, got, tt.want)
			}
		})
	}
}
