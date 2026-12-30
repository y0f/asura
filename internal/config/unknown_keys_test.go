package config

import (
	"bytes"
	"log/slog"
	"slices"
	"strings"
	"testing"
)

func loadWarnings(t *testing.T, yaml string) string {
	t.Helper()
	var log bytes.Buffer
	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	if _, err := loadYAML(t, yaml); err != nil {
		t.Fatal(err)
	}
	return log.String()
}

func TestUnknownKeysAreNamed(t *testing.T) {
	log := loadWarnings(t, `databse:
  path: other.db
database:
  retention_day: 7
  encryption_keys: do-not-log-this
monitor:
  retention_days: 7
auth:
  api_keys:
    - name: ops
      hash: `+HashAPIKey("ops")+`
      role_bindings:
        - role: viewer
          scope: {all: true, group_id: 3}
      <<: [{super_admn: true}]
`)
	var got []string
	for line := range strings.Lines(log) {
		_, warning, _ := strings.Cut(line, "configuration file\" ")
		got = append(got, strings.TrimSpace(warning))
	}
	want := []string{
		"key=databse line=1",
		"key=retention_day line=4",
		"key=encryption_keys line=5",
		"key=retention_days line=7",
		"key=group_id line=14",
		"key=super_admn line=15",
	}
	if !slices.Equal(got, want) {
		t.Errorf("warnings %q, want %q", got, want)
	}
}

func TestKnownKeysGiveNoWarning(t *testing.T) {
	for name, yaml := range map[string]string{
		"empty file":               "",
		"empty section":            "server:\n",
		"block that merges itself": "server: {}\n<<: {server: &a {<<: *a}}\n",
		"merged keys": `
auth:
  api_keys:
    - &ops
      name: ops
      hash: ` + HashAPIKey("ops") + `
      role: admin
    - <<: *ops
      name: other
      hash: ` + HashAPIKey("other") + `
`,
	} {
		if log := loadWarnings(t, yaml); log != "" {
			t.Errorf("%s: %s", name, log)
		}
	}
}
