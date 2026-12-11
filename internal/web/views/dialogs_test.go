package views

import (
	"regexp"
	"strings"
	"testing"
)

// Alpine calls an expression that evaluates to a function, so a directive that
// names the callback would run it as soon as the dialog opens.
func TestConfirmDialogDoesNotEvaluateItsCallback(t *testing.T) {
	var page strings.Builder
	if err := ConfirmModal().Render(t.Context(), &page); err != nil {
		t.Fatal(err)
	}
	directives := regexp.MustCompile(`\s((?:x-|:)[a-z-]+)="([^"]*)"`).FindAllStringSubmatch(page.String(), -1)
	if len(directives) == 0 {
		t.Fatal("no directives found")
	}
	for _, d := range directives {
		if strings.Contains(d[2], "callback") {
			t.Errorf("%s=%q evaluates the confirmed action", d[1], d[2])
		}
	}
}
