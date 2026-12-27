package storage

import (
	"fmt"
	"testing"
	"time"
)

func TestAmbiguousRequestDataIsNotAssignedToAgents(t *testing.T) {
	for settings, want := range map[string]bool{
		`{"headers":{"X-Key":"private"},"Headers":null}`:                false,
		`{"body":"private","BODY":""}`:                                  false,
		`{"headers":{"X-Key":"private","X-Key":""}}`:                    false,
		`{"steps":[{"body":"private","body":""}]}`:                      false,
		`{"steps":[{"body":"private"}],"\u017fteps":[]}`:                false,
		`{"method":"GET","expected_status":200,"steps":[{"name":"a"}]}`: true,
	} {
		if got := agentMayReceiveSettings(settings, false); got != want {
			t.Errorf("%s: %v, want %v", settings, got, want)
		}
	}
}

// Eight times the fields may take somewhat more than eight times as long, but
// not 64 times, as it would if every field were compared with all others.
func TestManyFieldsAreComparedInLinearTime(t *testing.T) {
	fastest := func(fields int) time.Duration {
		settings := []byte(`{"headers":{"a":""`)
		for i := range fields {
			settings = fmt.Appendf(settings, `,"x%d":""`, i)
		}
		settings = append(settings, "}}"...)
		best := time.Duration(1<<63 - 1)
		for range 3 {
			begin := time.Now()
			if repeatsField(settings) {
				t.Fatal("no field is repeated")
			}
			best = min(best, time.Since(begin))
		}
		return best
	}
	if few, many := fastest(5_000), fastest(40_000); many > 30*max(few, 2*time.Millisecond) { // clocks can be coarse
		t.Errorf("5,000 fields took %v, 40,000 took %v", few, many)
	}
}
