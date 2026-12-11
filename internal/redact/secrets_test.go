package redact

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRedactSettings(t *testing.T) {
	raw := json.RawMessage(`{"method":"GET","bearer_token":"s3cret","basic_auth_pass":""}`)
	out, set := RedactSettings(raw, MonitorSecretKeys["http"])
	if strings.Contains(string(out), "s3cret") {
		t.Fatalf("secret leaked: %s", out)
	}
	if !set["bearer_token"] || set["basic_auth_pass"] {
		t.Fatalf("unexpected set: %v", set)
	}
	if !strings.Contains(string(out), `"method":"GET"`) {
		t.Fatalf("non-secret field lost: %s", out)
	}
}

func TestMergeSecretsKeepsStoredWhenBlank(t *testing.T) {
	old := json.RawMessage(`{"bearer_token":"s3cret","method":"GET"}`)
	upd := json.RawMessage(`{"bearer_token":"","method":"POST"}`)
	got, err := MergeSecrets(upd, old, MonitorSecretKeys["http"], nil)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]string
	if err := json.Unmarshal(got, &m); err != nil {
		t.Fatal(err)
	}
	if m["bearer_token"] != "s3cret" || m["method"] != "POST" {
		t.Fatalf("got %v", m)
	}
}

func TestMergeSecretsReplacesWhenProvided(t *testing.T) {
	old := json.RawMessage(`{"password":"old"}`)
	upd := json.RawMessage(`{"password":"new"}`)
	got, err := MergeSecrets(upd, old, MonitorSecretKeys["redis"], nil)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(upd) {
		t.Fatalf("got %s", got)
	}
}

func TestMergeSecretsClearRemovesStored(t *testing.T) {
	old := json.RawMessage(`{"password":"old"}`)
	upd := json.RawMessage(`{"password":""}`)
	got, err := MergeSecrets(upd, old, MonitorSecretKeys["redis"], map[string]bool{"password": true})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(got), "old") {
		t.Fatalf("cleared secret was restored: %s", got)
	}
}

func TestMergeSecretsHandlesNonObjectInput(t *testing.T) {
	old := json.RawMessage(`{"bearer_token":"s3cret"}`)
	for _, upd := range []string{"null", "[]", "42", `"x"`} {
		got, err := MergeSecrets(json.RawMessage(upd), old, MonitorSecretKeys["http"], nil)
		if err == nil || got != nil {
			t.Errorf("MergeSecrets(%s) = %s, %v; want a rejected edit", upd, got, err)
		}
	}
}
