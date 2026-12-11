package views

import (
	"strings"
	"testing"
)

func TestMarkdownHeadingsStayBelowThePage(t *testing.T) {
	const want = "<h3>One</h3><h4>Two</h4><h5>Three</h5><p>#### Four<br>#Five</p>"
	if got := RenderMarkdown("# One\n## Two\n### Three\n#### Four\n#Five"); got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestMarkdownLinksKeepTheirParentheses(t *testing.T) {
	for markdown, want := range map[string]string{
		"[a](https://x.test/b_(c))d":     `href="https://x.test/b_(c)" target="_blank" rel="noopener">a</a>d`,
		"([a](https://x.test/b)).":       `(<a href="https://x.test/b" target="_blank" rel="noopener">a</a>).`,
		"[a](https://x.test/(b(c)d)) (e": `href="https://x.test/(b(c)d)" target="_blank" rel="noopener">a</a> (e`,
		"[a](https://x.test/(b":          "[a](https://x.test/(b",
		"[a](javascript:alert(1))":       "<p>a</p>",
	} {
		if got := RenderMarkdown(markdown); !strings.Contains(got, want) {
			t.Errorf("%s: got %s, want %s", markdown, got, want)
		}
	}
}
