package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoadRejectsNonPositiveWorkerIntervals(t *testing.T) {
	for _, field := range []struct{ section, name string }{
		{"database", "retention_period"},
		{"monitor", "heartbeat_check_interval"},
	} {
		for _, interval := range []string{"0s", "-1s", "1s"} {
			t.Run(field.name+"/"+interval, func(t *testing.T) {
				file := filepath.Join(t.TempDir(), "config.yaml")
				body := fmt.Sprintf("%s:\n  %s: %s\n", field.section, field.name, interval)
				if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
				_, err := Load(file)
				if interval == "1s" {
					if err != nil {
						t.Fatal(err)
					}
				} else if err == nil || !strings.Contains(err.Error(), field.section+"."+field.name) {
					t.Fatalf("expected actionable interval error, got %v", err)
				}
			})
		}
	}
}

func TestOddDefaultTimeoutIsRoundedUp(t *testing.T) {
	for configured, want := range map[string]time.Duration{
		"500ms": time.Second, "1500ms": 2 * time.Second, "10s": 10 * time.Second, "300s": 300 * time.Second, "10m": 300 * time.Second,
	} {
		path := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(path, []byte("monitor: {default_timeout: "+configured+"}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load(path)
		if err != nil || cfg.Monitor.DefaultTimeout != want {
			t.Errorf("%s: %v, want %v", configured, err, want)
		}
	}
	for _, timeout := range []time.Duration{0, -time.Second, 500 * time.Millisecond, 301 * time.Second} {
		cfg := Defaults()
		cfg.Monitor.DefaultTimeout = timeout
		if cfg.Validate() == nil {
			t.Errorf("%v accepted", timeout)
		}
	}
}
