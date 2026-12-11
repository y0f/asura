package apidocs

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"html"
	"html/template"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

//go:embed reference.tmpl
var referenceTemplate string

// Target says where a reference page will be served.
type Target struct {
	// Live pages are served by the API's own origin and can send requests.
	Live bool
	// GuideURL prefixes links to the written documentation.
	GuideURL string
	// SpecURL locates the OpenAPI document.
	SpecURL string
}

// Render writes the API reference as an HTML fragment.
func (s *Spec) Render(target Target) ([]byte, error) {
	r := renderer{spec: s, target: target}
	tmpl, err := template.New("reference").Funcs(template.FuncMap{
		"markdown": r.markdown,
		"inline":   r.inline,
		"fields":   r.fields,
		"typeName": r.typeName,
		"usedBy":   r.usedBy,
		"schema":   r.schemaExample,
		"json":     highlightJSON,
		"lower":    strings.ToLower,
		"slug":     slug,
		"origin":   markOrigin,
		"args":     func(p *page, op operation) operationArgs { return operationArgs{p, op} },
	}).Parse(referenceTemplate)
	if err != nil {
		return nil, err
	}
	page, err := r.page()
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := tmpl.Execute(&out, page); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

type renderer struct {
	spec   *Spec
	target Target
}

type page struct {
	Spec   *Spec
	Target Target
	Groups []group
	Errors []errorCode
	// Tester is the data the request tester needs, as JSON.
	Tester  template.JS
	Schemas []entry[*Schema]
	Count   int
}

type group struct {
	Tag
	Operations []operation
}

// legacyAnchors keeps links to the previous, handwritten reference working.
var legacyAnchors = map[string][]string{
	"monitors":       {"bulk-operations", "clone", "set-manual-status"},
	"agents":         {"admin-endpoints-api-key-auth", "running-an-agent"},
	"agent-protocol": {"agent-endpoints-x-agent-token-auth"},
	"heartbeat":      {"heartbeat-ping-no-auth"},
	"overview":       {"health-no-auth", "other", "server-sent-events"},
	"logs":           {"request-logs", "audit-log"},
	"administration": {"metrics-read-auth", "export-import", "database"},
}

func (g group) Anchors() []string { return legacyAnchors[g.Name] }

type operation struct {
	*Operation
	Auth      string
	Body      *bodyView
	Curl      []namedText
	Responses []responseView
}

type operationArgs struct {
	Page      *page
	Operation operation
}

type bodyView struct {
	Schema *Schema
}

type responseView struct {
	Status      string
	Text        string
	Description string
	ContentType string
	Schema      *Schema
	Code        string
	Example     string
}

type errorCode struct {
	Status      string
	Text        string
	Code        string
	Description string
}

type field struct {
	Name        string
	Type        template.HTML
	Required    bool
	Description string
	Limits      []string
	Enum        []string
}

func (r *renderer) page() (*page, error) {
	p := &page{Spec: r.spec, Target: r.target, Errors: r.errorCodes()}
	for _, schema := range r.spec.Components.Schemas {
		if !schema.Value.Scalar {
			p.Schemas = append(p.Schemas, schema)
		}
	}
	var tester []testerOperation
	for _, tag := range r.spec.Tags {
		g := group{Tag: tag}
		for _, op := range r.spec.Operations() {
			if !slices.Contains(op.Tags, tag.Name) {
				continue
			}
			view, err := r.operation(op)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", op.ID, err)
			}
			g.Operations = append(g.Operations, view)
			tester = append(tester, r.testerOperation(view))
		}
		p.Count += len(g.Operations)
		p.Groups = append(p.Groups, g)
	}
	encoded, err := json.Marshal(tester)
	if err != nil {
		return nil, err
	}
	p.Tester = template.JS(encoded)
	return p, nil
}

func (r *renderer) operation(op *Operation) (operation, error) {
	view := operation{Operation: op, Auth: r.spec.Scheme(op)}
	if op.RequestBody != nil {
		media := op.RequestBody.Content[0]
		bodies, err := r.spec.mediaExamples(media.Key, media.Value)
		if err != nil {
			return view, err
		}
		view.Body = &bodyView{Schema: media.Value.Schema}
		for _, body := range bodies {
			view.Curl = append(view.Curl, namedText{body.Name, r.curl(op, body.Text)})
		}
	} else {
		view.Curl = []namedText{{Text: r.curl(op, "")}}
	}
	for _, response := range op.Responses {
		status, err := strconv.Atoi(response.Key)
		if err != nil {
			return view, err
		}
		rv := responseView{Status: response.Key, Text: http.StatusText(status), Description: response.Value.Description}
		if len(response.Value.Content) > 0 {
			media := response.Value.Content[0]
			examples, err := r.spec.mediaExamples(media.Key, media.Value)
			if err != nil {
				return view, err
			}
			rv.ContentType, rv.Schema, rv.Example = media.Key, media.Value.Schema, examples[0].Text
			rv.Code = exampleCode(examples[0].Text)
		}
		view.Responses = append(view.Responses, rv)
	}
	return view, nil
}

// Success is the first successful response, shown next to the request.
func (o operation) Success() *responseView {
	for i, response := range o.Responses {
		if response.Status[0] == '2' {
			return &o.Responses[i]
		}
	}
	return nil
}

func (o operation) Failures() []responseView {
	return slices.DeleteFunc(slices.Clone(o.Responses), func(r responseView) bool { return r.Status[0] == '2' })
}

func exampleCode(example string) string {
	var body struct {
		Code string `json:"code"`
	}
	if json.Unmarshal([]byte(example), &body) != nil {
		return ""
	}
	return body.Code
}

func (r *renderer) errorCodes() []errorCode {
	statuses := make(map[string]string)
	for _, op := range r.spec.Operations() {
		for _, response := range op.Responses {
			for _, shared := range r.spec.Components.Responses {
				if shared.Value == response.Value {
					statuses[shared.Key] = response.Key
				}
			}
		}
	}
	var codes []errorCode
	for _, shared := range r.spec.Components.Responses {
		status, _ := strconv.Atoi(statuses[shared.Key])
		code := shared.Value.Content[0].Value.Example
		var body struct {
			Code string `yaml:"code"`
		}
		_ = code.Decode(&body)
		if status == 0 || slices.ContainsFunc(codes, func(e errorCode) bool { return e.Code == body.Code }) {
			continue
		}
		codes = append(codes, errorCode{strconv.Itoa(status), http.StatusText(status), body.Code, shared.Value.Description})
	}
	slices.SortStableFunc(codes, func(a, b errorCode) int { return strings.Compare(a.Status, b.Status) })
	return codes
}

// Origin stands for the reader's server in example commands. The page script
// replaces it when the real address is known.
const Origin = "https://asura.example.com"

// markOrigin wraps the placeholder address for the page script.
func markOrigin(text string) template.HTML {
	escaped := html.EscapeString(text)
	return template.HTML(strings.ReplaceAll(escaped, Origin, "<span data-origin>"+Origin+"</span>"))
}

func (r *renderer) curl(op *Operation, body string) string {
	lines := []string{"curl " + strconv.Quote(Origin+examplePath(op))}
	if op.Method != http.MethodGet {
		lines[0] = "curl -X " + op.Method + " " + strconv.Quote(Origin+examplePath(op))
	}
	if op.ID == "streamEvents" {
		lines[0] = strings.Replace(lines[0], "curl", "curl -N", 1)
	}
	switch r.spec.Scheme(op) {
	case "ApiKey":
		lines = append(lines, `-H "`+r.header(op)+`: $ASURA_KEY"`)
	case "AgentToken":
		lines = append(lines, `-H "`+r.header(op)+`: $ASURA_AGENT_TOKEN"`)
	}
	if body != "" {
		lines = append(lines, `-H "Content-Type: application/json"`, "-d '"+strings.ReplaceAll(body, "'", `'\''`)+"'")
	}
	return strings.Join(lines, " \\\n  ")
}

func (r *renderer) header(op *Operation) string {
	scheme, ok := r.spec.Components.SecuritySchemes.Get(r.spec.Scheme(op))
	if !ok {
		return ""
	}
	return scheme.Header
}

func examplePath(op *Operation) string {
	path := op.Path
	for _, parameter := range op.Parameters {
		if parameter.In == "path" {
			path = strings.ReplaceAll(path, "{"+parameter.Name+"}", fmt.Sprint(parameter.Example))
		}
	}
	return path
}

type testerOperation struct {
	ID         string            `json:"id"`
	Method     string            `json:"method"`
	Path       string            `json:"path"`
	Summary    string            `json:"summary"`
	Header     string            `json:"header,omitempty"`
	Optional   bool              `json:"optional,omitempty"`
	Stream     bool              `json:"stream,omitempty"`
	Parameters []testerParameter `json:"parameters,omitempty"`
	Body       string            `json:"body,omitempty"`
}

type testerParameter struct {
	Name        string   `json:"name"`
	In          string   `json:"in"`
	Required    bool     `json:"required,omitempty"`
	Description string   `json:"description,omitempty"`
	Example     string   `json:"example,omitempty"`
	Enum        []string `json:"enum,omitempty"`
}

func (r *renderer) testerOperation(op operation) testerOperation {
	view := testerOperation{
		ID: op.ID, Method: op.Method, Path: op.Path, Summary: op.Summary,
		Header: r.header(op.Operation), Optional: op.Auth == "PagePassword", Stream: op.ID == "streamEvents",
	}
	for _, parameter := range op.Parameters {
		schema := r.spec.resolve(parameter.Schema)
		example := ""
		if parameter.Example != nil {
			example = fmt.Sprint(parameter.Example)
		} else if schema.Default != nil {
			example = fmt.Sprint(schema.Default)
		}
		enum := schema.Enum
		if slices.Equal(schema.Type, typeNames{"boolean"}) {
			enum = []string{"true", "false"}
		}
		view.Parameters = append(view.Parameters, testerParameter{
			Name: parameter.Name, In: parameter.In, Required: parameter.Required,
			Description: parameter.Description, Example: example, Enum: enum,
		})
	}
	if op.RequestBody != nil {
		media := op.RequestBody.Content[0]
		if bodies, err := r.spec.mediaExamples(media.Key, media.Value); err == nil {
			view.Body = bodies[0].Text
		}
	}
	return view
}

func (r *renderer) fields(schema *Schema) []field {
	schema = r.spec.resolve(schema)
	var fields []field
	for _, property := range schema.Properties {
		fields = append(fields, r.field(property.Key, property.Value, slices.Contains(schema.Required, property.Key)))
	}
	return fields
}

func (r *renderer) field(name string, schema *Schema, required bool) field {
	resolved := r.spec.resolve(schema)
	description := schema.Description
	if description == "" {
		description = resolved.Description
	}
	f := field{Name: name, Type: r.typeName(schema), Required: required, Description: description, Enum: resolved.Enum}
	if resolved.Items != nil {
		if items := r.spec.resolve(resolved.Items); items.Scalar {
			f.Enum = items.Enum
		}
	}
	number := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
	switch id := resolved.Scalar && resolved.Format == "int64"; {
	case id:
	case resolved.Minimum != nil && resolved.Maximum != nil:
		f.Limits = append(f.Limits, number(*resolved.Minimum)+" to "+number(*resolved.Maximum))
	case resolved.Minimum != nil:
		f.Limits = append(f.Limits, "at least "+number(*resolved.Minimum))
	}
	if resolved.MaxLength != nil {
		f.Limits = append(f.Limits, "up to "+strconv.Itoa(*resolved.MaxLength)+" characters")
	}
	switch {
	case resolved.MinItems != nil && resolved.MaxItems != nil:
		f.Limits = append(f.Limits, fmt.Sprintf("%d to %d items", *resolved.MinItems, *resolved.MaxItems))
	case resolved.MinItems != nil:
		f.Limits = append(f.Limits, fmt.Sprintf("at least %d item", *resolved.MinItems))
	}
	if resolved.Default != nil {
		f.Limits = append(f.Limits, fmt.Sprintf("default %v", resolved.Default))
	}
	return f
}

// Fields describes an operation's path and query parameters.
func (p *page) Fields(op operation) []field {
	r := renderer{spec: p.Spec, target: p.Target}
	var fields []field
	for _, parameter := range op.Parameters {
		f := r.field(parameter.Name, parameter.Schema, parameter.Required)
		f.Description = parameter.Description
		fields = append(fields, f)
	}
	return fields
}

func (r *renderer) typeName(schema *Schema) template.HTML {
	if schema == nil {
		return ""
	}
	if schema.Ref != "" {
		name := refName(schema.Ref)
		if resolved := r.spec.resolve(schema); resolved.Scalar {
			return r.typeName(resolved)
		}
		return template.HTML(`<a href="#schema-` + slug(name) + `">` + html.EscapeString(name) + `</a>`)
	}
	if len(schema.OneOf) > 0 {
		var names []string
		for _, option := range schema.OneOf {
			names = append(names, string(r.typeName(option)))
		}
		return template.HTML(strings.Join(names, " or "))
	}
	var names []string
	for _, name := range schema.Type {
		switch {
		case name == "array" && schema.Items != nil:
			name = string(r.typeName(schema.Items)) + "[]"
		case name == "string" && schema.Format == "date-time":
			name = "timestamp"
		case name == "string" && schema.Format == "date":
			name = "date"
		}
		names = append(names, name)
	}
	return template.HTML(strings.Join(names, " or "))
}

func (r *renderer) schemaExample(schema *Schema) (string, error) {
	var out bytes.Buffer
	if err := r.spec.example(&out, schema); err != nil {
		return "", err
	}
	return indentJSON(out.Bytes()), nil
}

// usedBy lists the operations that send or return a schema directly.
func (r *renderer) usedBy(name string) []*Operation {
	var operations []*Operation
	refersTo := func(media orderedMap[*MediaType]) bool {
		for _, m := range media {
			for _, schema := range append([]*Schema{m.Value.Schema, m.Value.Schema.Items}, m.Value.Schema.OneOf...) {
				if schema != nil && refName("/"+schema.Ref) == name {
					return true
				}
			}
		}
		return false
	}
	for _, op := range r.spec.Operations() {
		used := op.RequestBody != nil && refersTo(op.RequestBody.Content)
		for _, response := range op.Responses {
			used = used || response.Key[0] == '2' && refersTo(response.Value.Content)
		}
		if used {
			operations = append(operations, op)
		}
	}
	return operations
}

var (
	codeSpan  = regexp.MustCompile("`([^`]+)`")
	linkSpan  = regexp.MustCompile(`\[([^\]]+)\]\(([^)\s]+)\)`)
	paragraph = regexp.MustCompile(`\n\s*\n`)
)

// inline renders the small Markdown subset descriptions use.
func (r *renderer) inline(text string) template.HTML {
	escaped := html.EscapeString(strings.TrimSpace(text))
	escaped = codeSpan.ReplaceAllString(escaped, "<code>$1</code>")
	escaped = linkSpan.ReplaceAllString(escaped, `<a href="`+r.target.GuideURL+`$2">$1</a>`)
	return template.HTML(escaped)
}

func (r *renderer) markdown(text string) template.HTML {
	if strings.TrimSpace(text) == "" {
		return ""
	}
	var out strings.Builder
	for _, block := range paragraph.Split(strings.TrimSpace(text), -1) {
		out.WriteString("<p>" + string(r.inline(block)) + "</p>")
	}
	return template.HTML(out.String())
}

var jsonToken = regexp.MustCompile(`"(?:[^"\\]|\\.)*"(\s*:)?|\b(?:true|false|null)\b|-?\b\d+(?:\.\d+)?\b`)

func highlightJSON(text string) template.HTML {
	var out strings.Builder
	last := 0
	for _, m := range jsonToken.FindAllStringSubmatchIndex(text, -1) {
		out.WriteString(html.EscapeString(text[last:m[0]]))
		class, end := "n", m[1]
		switch {
		case m[2] >= 0:
			class, end = "k", m[2]
		case text[m[0]] == '"':
			class = "s"
		}
		out.WriteString(`<span class="j-` + class + `">` + html.EscapeString(text[m[0]:end]) + `</span>`)
		last = end
	}
	out.WriteString(html.EscapeString(text[last:]))
	return template.HTML(out.String())
}

func slug(name string) string {
	return strings.ToLower(strings.NewReplacer(" ", "-", "_", "-").Replace(name))
}
