package storage

import (
	"fmt"
	"strings"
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

func TestManyFieldsAreComparedQuickly(t *testing.T) {
	var settings strings.Builder
	settings.WriteString(`{"headers":{"a":""`)
	for i := range 50_000 {
		fmt.Fprintf(&settings, `,"x%d":""`, i)
	}
	settings.WriteString("}}")
	begin := time.Now()
	agentMayReceiveSettings(settings.String(), false)
	if took := time.Since(begin); took > time.Second {
		t.Errorf("took %v", took)
	}
}
