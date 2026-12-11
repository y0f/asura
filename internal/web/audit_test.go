package web

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The calls that pass a variable record these.
var variableAuditActions = []string{"acknowledge", "resolve", "pause", "resume", "bulk_pause", "bulk_resume", "bulk_delete", "bulk_set_group"}

func TestAuditFilterOffersEverythingRecorded(t *testing.T) {
	actions := make(map[string]bool)
	for _, action := range variableAuditActions {
		actions[action] = true
	}
	entities := make(map[string]bool)
	recorded := regexp.MustCompile(`(?:audit\.record\([^"\n]*actor, |auditLogin\(r, )"(\w+)",`)
	entity := regexp.MustCompile(`(?m)^(?:const|\t)\s*\w+Entity\s*= "(\w+)"|Entity: "(\w+)"|audit\.record\([^"\n]*"\w+", "(\w+)"`)
	for _, pattern := range []string{"*.go", "../app/*.go"} {
		files, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			if strings.HasSuffix(file, "_test.go") {
				continue
			}
			source, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			for _, match := range recorded.FindAllStringSubmatch(string(source), -1) {
				actions[match[1]] = true
			}
			for _, match := range entity.FindAllStringSubmatch(string(source), -1) {
				entities[match[1]+match[2]+match[3]] = true
			}
		}
	}
	if !actions["override"] || !actions["login_totp_replay"] || !entities["session"] || !entities["database"] || !entities["monitor_group"] {
		t.Fatalf("the source was misread: %v, %v", actions, entities)
	}

	h, _ := storeHandler(t)
	w := httptest.NewRecorder()
	h.AuditLog(w, adminRequest("GET", "/audit", nil))
	action, entityList, _ := strings.Cut(w.Body.String(), `name="entity"`)
	for name := range actions {
		if !strings.Contains(action, `<option value="`+name+`"`) {
			t.Errorf("no filter for the action %s", name)
		}
	}
	for name := range entities {
		if !strings.Contains(entityList, `<option value="`+name+`"`) {
			t.Errorf("no filter for the entity %s", name)
		}
	}
}
