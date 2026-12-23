package apidocs

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

func loadSpec(t *testing.T) *Spec {
	t.Helper()
	spec, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	return spec
}

func TestOperationsAreComplete(t *testing.T) {
	spec := loadSpec(t)
	ids := make(map[string]bool)
	for _, op := range spec.Operations() {
		t.Run(op.ID, func(t *testing.T) {
			if op.ID == "" || ids[op.ID] {
				t.Errorf("%s %s needs a unique operationId", op.Method, op.Path)
			}
			ids[op.ID] = true
			if op.Summary == "" {
				t.Error("missing summary")
			}
			if len(op.Tags) != 1 || !slices.ContainsFunc(spec.Tags, func(tag Tag) bool { return tag.Name == op.Tags[0] }) {
				t.Errorf("tags = %v, want one declared tag", op.Tags)
			}
			if spec.Scheme(op) == "ApiKey" && op.Permissions == nil {
				t.Error("an operation that takes an API key must list x-permissions, even when empty")
			}
			for _, name := range pathParameters(op.Path) {
				if !slices.ContainsFunc(op.Parameters, func(p *Parameter) bool { return p.In == "path" && p.Name == name && p.Required && p.Example != nil }) {
					t.Errorf("path parameter %q needs a required parameter with an example", name)
				}
			}
			if !slices.ContainsFunc(op.Responses, func(r entry[*Response]) bool { return r.Key[0] == '2' }) {
				t.Error("no successful response")
			}
		})
	}
}

func pathParameters(path string) []string {
	var names []string
	for _, m := range regexp.MustCompile(`\{(\w+)\}`).FindAllStringSubmatch(path, -1) {
		names = append(names, m[1])
	}
	return names
}

func TestReferencesResolve(t *testing.T) {
	spec := loadSpec(t)
	document, err := spec.JSON()
	if err != nil {
		t.Fatal(err)
	}
	var root any
	if err := json.Unmarshal(document, &root); err != nil {
		t.Fatal(err)
	}
	used := make(map[string]bool)
	var visit func(any)
	visit = func(value any) {
		switch value := value.(type) {
		case map[string]any:
			if ref, ok := value["$ref"].(string); ok {
				used[ref] = true
				target := root
				for _, part := range strings.Split(strings.TrimPrefix(ref, "#/"), "/") {
					object, _ := target.(map[string]any)
					target = object[part]
				}
				if target == nil {
					t.Errorf("unresolved reference %s", ref)
				}
			}
			for _, child := range value {
				visit(child)
			}
		case []any:
			for _, child := range value {
				visit(child)
			}
		}
	}
	visit(root)
	for _, schema := range spec.Components.Schemas {
		if !used["#/components/schemas/"+schema.Key] {
			t.Errorf("schema %s is not used", schema.Key)
		}
	}
}

func TestExamplesMatchTheirSchemas(t *testing.T) {
	spec := loadSpec(t)
	for _, op := range spec.Operations() {
		check := func(label string, content orderedMap[*MediaType]) {
			for _, media := range content {
				if media.Key != "application/json" {
					continue
				}
				examples, err := spec.mediaExamples(media.Key, media.Value)
				if err != nil {
					t.Fatal(err)
				}
				for _, example := range examples {
					for _, problem := range spec.validate(media.Value.Schema, []byte(example.Text)) {
						t.Errorf("%s %s %s: %s", op.ID, label, example.Name, problem)
					}
				}
			}
		}
		if op.RequestBody != nil {
			check("request", op.RequestBody.Content)
		}
		for _, response := range op.Responses {
			check(response.Key, response.Value.Content)
		}
	}
}

func TestReferencePage(t *testing.T) {
	recorder := httptest.NewRecorder()
	Page("frame-ancestors 'none'")(recorder, httptest.NewRequest(http.MethodGet, "/api/docs", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d", recorder.Code)
	}
	policy := recorder.Header().Get("Content-Security-Policy")
	if strings.Contains(policy, "unsafe") || !strings.HasSuffix(policy, "frame-ancestors 'none'") {
		t.Errorf("content security policy = %q", policy)
	}

	root, err := html.Parse(recorder.Body)
	if err != nil {
		t.Fatal(err)
	}
	ids := make(map[string]bool)
	var fragments []string
	var visit func(*html.Node)
	visit = func(node *html.Node) {
		for _, attr := range node.Attr {
			switch {
			case attr.Key == "id" && ids[attr.Val]:
				t.Errorf("duplicate id %q", attr.Val)
			case attr.Key == "id":
				ids[attr.Val] = true
			case attr.Key == "href" && strings.HasPrefix(attr.Val, "#"):
				fragments = append(fragments, attr.Val[1:])
			case attr.Key == "style" || strings.HasPrefix(attr.Key, "on"):
				t.Errorf("inline %s is blocked by the content security policy", attr.Key)
			}
		}
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			visit(child)
		}
	}
	visit(root)
	for _, fragment := range fragments {
		if !ids[fragment] {
			t.Errorf("link to missing #%s", fragment)
		}
	}
	for _, op := range loadSpec(t).Operations() {
		if !ids[op.ID] {
			t.Errorf("operation %s is missing from the page", op.ID)
		}
	}
}

func TestAssetsAreEmbedded(t *testing.T) {
	for _, name := range []string{"site.css", "api.css", "api.js", "site.js", "favicon.svg", "wordmark.svg", "wordmark-dark.svg", "fonts/geist.woff2", "fonts/geist-mono.woff2"} {
		recorder := httptest.NewRecorder()
		Assets().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/"+name, nil))
		if recorder.Code != http.StatusOK || recorder.Body.Len() == 0 {
			t.Errorf("%s: status %d, %d bytes", name, recorder.Code, recorder.Body.Len())
		}
	}
}

func TestSiteFiles(t *testing.T) {
	files, err := SiteFiles()
	if err != nil {
		t.Fatal(err)
	}
	reference := files["_includes/api-reference.html"]
	if bytes.Contains(reference, []byte("data-live")) || bytes.Contains(reference, []byte(`class="send"`)) {
		t.Error("the public reference must not offer to send requests")
	}
}

func TestMarkdownIsEscaped(t *testing.T) {
	r := renderer{target: Target{GuideURL: "https://example.com/"}}
	got := string(r.inline("<b> `a<b` [Guide](guide.html)"))
	want := `&lt;b&gt; <code>a&lt;b</code> <a href="https://example.com/guide.html">Guide</a>`
	if got != want {
		t.Errorf("inline() = %s, want %s", got, want)
	}
}

func TestValidateReportsMismatches(t *testing.T) {
	spec := loadSpec(t)
	schema := &Schema{Ref: "#/components/schemas/Error"}
	tests := map[string]struct {
		body string
		want string
	}{
		"valid":         {`{"error":"x","code":"not_found"}`, ""},
		"missing":       {`{"error":"x"}`, "$.code: missing"},
		"undocumented":  {`{"error":"x","code":"not_found","extra":1}`, "$.extra: not documented"},
		"wrong type":    {`{"error":1,"code":"not_found"}`, "$.error: number, want string"},
		"unknown value": {`{"error":"x","code":"nope"}`, `$.code: "nope" is not a documented value`},
		"null":          {`{"error":null,"code":"not_found"}`, "$.error: null, want string"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if got := strings.Join(spec.validate(schema, []byte(tt.body)), "; "); got != tt.want {
				t.Errorf("validate() = %q, want %q", got, tt.want)
			}
		})
	}
}
