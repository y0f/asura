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

func TestMarkdownEmphasis(t *testing.T) {
	for markdown, want := range map[string]string{
		// Not emphasis.
		"backup_db_prod":           "backup_db_prod",
		"backup__db__prod":         "backup__db__prod",
		"überwachung_öl_größe":     "überwachung_öl_größe",
		"https://x.test/a_b_c":     "https://x.test/a_b_c",
		"_private_key":             "_private_key",
		"2 * 3 * 4":                "2 * 3 * 4",
		"2 ** 3 ** 4":              "2 ** 3 ** 4",
		"a _ b _ c":                "a _ b _ c",
		"*.log and *.txt":          "*.log and *.txt",
		"****":                     "****",
		"*.log or `*.txt`":         "*.log or <code>*.txt</code>",
		"_a `b_` c":                "_a <code>b_</code> c",
		"a_b_<script>\"&_c_d":      "a_b_&lt;script&gt;\"&amp;_c_d",
		"_x [a](https://x.test/_)": `_x <a href="https://x.test/_" target="_blank" rel="noopener">a</a>`,

		// Emphasis.
		"*a* _b_ **c** __d__":  "<em>a</em> <em>b</em> <strong>c</strong> <strong>d</strong>",
		"(_a_), \"__b__\".":    "(<em>a</em>), \"<strong>b</strong>\".",
		"_backup_db_prod_":     "<em>backup_db_prod</em>",
		"2*3*4":                "2<em>3</em>4",
		"*.log and *all*":      "*.log and <em>all</em>",
		"***a***":              "<em><strong>a</strong></em>",
		"*a **b** c*":          "<em>a <strong>b</strong> c</em>",
		"*a **b***":            "<em>a <strong>b</strong></em>",
		"**a*":                 "*<em>a</em>",
		"*a**b*":               "<em>a**b</em>",
		"*a _b* c_":            "<em>a _b</em> c_",
		"**<b>** *&*":          "<strong>&lt;b&gt;</strong> <em>&amp;</em>",
		"_a b_c [d](x:y) `e`_": "<em>a b_c d <code>e</code></em>",
	} {
		if got := RenderMarkdown(markdown); got != "<p>"+want+"</p>" {
			t.Errorf("%s: got %s, want <p>%s</p>", markdown, got, want)
		}
	}
}
