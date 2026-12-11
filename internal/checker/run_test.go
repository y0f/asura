package checker

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/y0f/asura/v4/internal/model"
)

type funcChecker func() (*Result, error)

func (funcChecker) Type() string { return "http" }
func (f funcChecker) Check(context.Context, *model.Monitor) (*Result, error) {
	return f()
}

func TestRunContainsCheckerDefects(t *testing.T) {
	for _, tc := range []struct {
		name    string
		check   funcChecker
		wantLog string
	}{
		{"panic", func() (*Result, error) { panic("index out of range") }, "index out of range"},
		{"no result", func() (*Result, error) { return nil, nil }, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var log bytes.Buffer
			result, err := Run(context.Background(), tc.check, &model.Monitor{ID: 7}, slog.New(slog.NewTextHandler(&log, nil)))
			if result != nil || err == nil || strings.Contains(err.Error(), "index out of range") {
				t.Fatalf("result=%+v err=%v", result, err)
			}
			if !strings.Contains(log.String(), tc.wantLog) {
				t.Errorf("log %q does not contain %q", log.String(), tc.wantLog)
			}
			if tc.wantLog != "" && (!strings.Contains(log.String(), "monitor_id=7") || !strings.Contains(log.String(), "run_test.go")) {
				t.Errorf("log names neither the monitor nor the stack: %s", log.String())
			}
		})
	}
}
