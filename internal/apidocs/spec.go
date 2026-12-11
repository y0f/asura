// Package apidocs turns the OpenAPI description of the HTTP API into the
// reference page and the JSON document the server publishes.
package apidocs

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

//go:embed openapi.yaml
var source []byte

type Spec struct {
	Info struct {
		Title       string `yaml:"title"`
		Version     string `yaml:"version"`
		Description string `yaml:"description"`
	} `yaml:"info"`
	Tags       []Tag                 `yaml:"tags"`
	Paths      orderedMap[*PathItem] `yaml:"paths"`
	Components struct {
		SecuritySchemes orderedMap[*SecurityScheme] `yaml:"securitySchemes"`
		Parameters      orderedMap[*Parameter]      `yaml:"parameters"`
		Responses       orderedMap[*Response]       `yaml:"responses"`
		Schemas         orderedMap[*Schema]         `yaml:"schemas"`
	} `yaml:"components"`
	Security []map[string][]string `yaml:"security"`

	root *yaml.Node
}

type Tag struct {
	Name        string `yaml:"name"`
	Title       string `yaml:"x-displayName"`
	Description string `yaml:"description"`
}

type SecurityScheme struct {
	Header      string `yaml:"name"`
	Description string `yaml:"description"`
}

type PathItem struct {
	Parameters []*Parameter `yaml:"parameters"`
	Get        *Operation   `yaml:"get"`
	Post       *Operation   `yaml:"post"`
	Put        *Operation   `yaml:"put"`
	Delete     *Operation   `yaml:"delete"`
}

type Operation struct {
	ID          string                 `yaml:"operationId"`
	Tags        []string               `yaml:"tags"`
	Summary     string                 `yaml:"summary"`
	Description string                 `yaml:"description"`
	Permissions []string               `yaml:"x-permissions"`
	Notes       []string               `yaml:"x-notes"`
	Parameters  []*Parameter           `yaml:"parameters"`
	RequestBody *RequestBody           `yaml:"requestBody"`
	Responses   orderedMap[*Response]  `yaml:"responses"`
	Security    *[]map[string][]string `yaml:"security"`

	Method string `yaml:"-"`
	Path   string `yaml:"-"`
}

type Parameter struct {
	Ref         string  `yaml:"$ref"`
	Name        string  `yaml:"name"`
	In          string  `yaml:"in"`
	Description string  `yaml:"description"`
	Required    bool    `yaml:"required"`
	Schema      *Schema `yaml:"schema"`
	Example     any     `yaml:"example"`
}

type RequestBody struct {
	Content orderedMap[*MediaType] `yaml:"content"`
}

type Response struct {
	Ref         string                 `yaml:"$ref"`
	Description string                 `yaml:"description"`
	Content     orderedMap[*MediaType] `yaml:"content"`
}

type MediaType struct {
	Schema   *Schema                   `yaml:"schema"`
	Example  yaml.Node                 `yaml:"example"`
	Examples orderedMap[*NamedExample] `yaml:"examples"`
}

type NamedExample struct {
	Value yaml.Node `yaml:"value"`
}

type Schema struct {
	Ref         string              `yaml:"$ref"`
	Type        typeNames           `yaml:"type"`
	Format      string              `yaml:"format"`
	Description string              `yaml:"description"`
	Properties  orderedMap[*Schema] `yaml:"properties"`
	Required    []string            `yaml:"required"`
	Items       *Schema             `yaml:"items"`
	OneOf       []*Schema           `yaml:"oneOf"`
	Enum        []string            `yaml:"enum"`
	Default     any                 `yaml:"default"`
	Examples    []yaml.Node         `yaml:"examples"`
	Minimum     *float64            `yaml:"minimum"`
	Maximum     *float64            `yaml:"maximum"`
	MinItems    *int                `yaml:"minItems"`
	MaxItems    *int                `yaml:"maxItems"`
	MaxLength   *int                `yaml:"maxLength"`
	Scalar      bool                `yaml:"x-scalar"`
}

// typeNames accepts both forms of the JSON Schema type keyword.
type typeNames []string

func (t *typeNames) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode {
		*t = typeNames{node.Value}
		return nil
	}
	return node.Decode((*[]string)(t))
}

type entry[T any] struct {
	Key   string
	Value T
}

// orderedMap keeps the order in which the specification lists its entries.
type orderedMap[T any] []entry[T]

func (m *orderedMap[T]) UnmarshalYAML(node *yaml.Node) error {
	pairs, err := mappingPairs(node)
	if err != nil {
		return err
	}
	for _, pair := range pairs {
		var value T
		if err := pair.Value.Decode(&value); err != nil {
			return fmt.Errorf("%s: %w", pair.Key, err)
		}
		*m = append(*m, entry[T]{pair.Key, value})
	}
	return nil
}

func (m orderedMap[T]) Get(key string) (T, bool) {
	for _, e := range m {
		if e.Key == key {
			return e.Value, true
		}
	}
	var zero T
	return zero, false
}

// mappingPairs lists a mapping's entries with merge keys expanded. Like YAML,
// an explicit key wins over a merged one; it keeps the position it was given.
func mappingPairs(node *yaml.Node) (orderedMap[*yaml.Node], error) {
	node = dealias(node)
	if node.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("line %d: expected a mapping", node.Line)
	}
	explicit := make(map[string]bool)
	for i := 0; i < len(node.Content); i += 2 {
		explicit[node.Content[i].Value] = true
	}
	var pairs orderedMap[*yaml.Node]
	for i := 0; i < len(node.Content); i += 2 {
		key, value := node.Content[i], node.Content[i+1]
		if key.Tag != "!!merge" {
			pairs = append(pairs, entry[*yaml.Node]{key.Value, value})
			continue
		}
		merged, err := mappingPairs(value)
		if err != nil {
			return nil, err
		}
		for _, pair := range merged {
			if _, exists := pairs.Get(pair.Key); !explicit[pair.Key] && !exists {
				pairs = append(pairs, pair)
			}
		}
	}
	return pairs, nil
}

func dealias(node *yaml.Node) *yaml.Node {
	for node.Kind == yaml.AliasNode {
		node = node.Alias
	}
	return node
}

func Load() (*Spec, error) {
	var document yaml.Node
	if err := yaml.Unmarshal(source, &document); err != nil {
		return nil, fmt.Errorf("parse openapi.yaml: %w", err)
	}
	spec := &Spec{root: document.Content[0]}
	if err := spec.root.Decode(spec); err != nil {
		return nil, fmt.Errorf("parse openapi.yaml: %w", err)
	}
	for _, path := range spec.Paths {
		for method, op := range path.Value.methods() {
			op.Method, op.Path = method, path.Key
			op.Parameters = append(slices.Clone(path.Value.Parameters), op.Parameters...)
			for i, parameter := range op.Parameters {
				if parameter.Ref == "" {
					continue
				}
				resolved, ok := spec.Components.Parameters.Get(refName(parameter.Ref))
				if !ok {
					return nil, fmt.Errorf("%s %s: unknown parameter %s", method, path.Key, parameter.Ref)
				}
				op.Parameters[i] = resolved
			}
			for i, response := range op.Responses {
				if response.Value.Ref == "" {
					continue
				}
				resolved, ok := spec.Components.Responses.Get(refName(response.Value.Ref))
				if !ok {
					return nil, fmt.Errorf("%s %s: unknown response %s", method, path.Key, response.Value.Ref)
				}
				op.Responses[i].Value = resolved
			}
			slices.SortStableFunc(op.Responses, func(a, b entry[*Response]) int { return strings.Compare(a.Key, b.Key) })
		}
	}
	return spec, nil
}

func (p *PathItem) methods() func(func(string, *Operation) bool) {
	return func(yield func(string, *Operation) bool) {
		for _, m := range []struct {
			name string
			op   *Operation
		}{{"GET", p.Get}, {"POST", p.Post}, {"PUT", p.Put}, {"DELETE", p.Delete}} {
			if m.op != nil && !yield(m.name, m.op) {
				return
			}
		}
	}
}

// Operations lists every operation in the order of the specification.
func (s *Spec) Operations() []*Operation {
	var operations []*Operation
	for _, path := range s.Paths {
		for _, op := range path.Value.methods() {
			operations = append(operations, op)
		}
	}
	return operations
}

// Scheme names the credential an operation takes: "ApiKey", "AgentToken",
// "PagePassword" when it is optional, or "" for none.
func (s *Spec) Scheme(op *Operation) string {
	security := s.Security
	if op.Security != nil {
		security = *op.Security
	}
	for _, requirement := range security {
		for name := range requirement {
			return name
		}
	}
	return ""
}

func (s *Spec) resolve(schema *Schema) *Schema {
	if schema == nil || schema.Ref == "" {
		return schema
	}
	target, ok := s.Components.Schemas.Get(refName(schema.Ref))
	if !ok {
		return &Schema{}
	}
	return target
}

func refName(ref string) string {
	return ref[strings.LastIndexByte(ref, '/')+1:]
}

// JSON encodes the specification without its YAML-only anchors.
func (s *Spec) JSON() ([]byte, error) {
	var compact bytes.Buffer
	pairs, err := mappingPairs(s.root)
	if err != nil {
		return nil, err
	}
	pairs = slices.DeleteFunc(pairs, func(e entry[*yaml.Node]) bool { return strings.HasPrefix(e.Key, "x-") })
	if err := writePairs(&compact, pairs); err != nil {
		return nil, err
	}
	var indented bytes.Buffer
	if err := json.Indent(&indented, compact.Bytes(), "", "  "); err != nil {
		return nil, err
	}
	indented.WriteByte('\n')
	return indented.Bytes(), nil
}

func writePairs(out *bytes.Buffer, pairs orderedMap[*yaml.Node]) error {
	out.WriteByte('{')
	for i, pair := range pairs {
		if i > 0 {
			out.WriteByte(',')
		}
		writeJSONString(out, pair.Key)
		out.WriteByte(':')
		if err := writeNode(out, pair.Value); err != nil {
			return err
		}
	}
	out.WriteByte('}')
	return nil
}

func writeNode(out *bytes.Buffer, node *yaml.Node) error {
	node = dealias(node)
	switch node.Kind {
	case yaml.MappingNode:
		pairs, err := mappingPairs(node)
		if err != nil {
			return err
		}
		return writePairs(out, pairs)
	case yaml.SequenceNode:
		out.WriteByte('[')
		for i, item := range node.Content {
			if i > 0 {
				out.WriteByte(',')
			}
			if err := writeNode(out, item); err != nil {
				return err
			}
		}
		out.WriteByte(']')
		return nil
	}
	var value any
	if err := node.Decode(&value); err != nil {
		return err
	}
	switch value := value.(type) {
	case nil:
		out.WriteString("null")
	case bool:
		out.WriteString(strconv.FormatBool(value))
	case int:
		out.WriteString(strconv.Itoa(value))
	case float64:
		out.WriteString(strconv.FormatFloat(value, 'f', -1, 64))
	case string:
		writeJSONString(out, value)
	default:
		return fmt.Errorf("line %d: unsupported value %v", node.Line, value)
	}
	return nil
}

func writeJSONString(out *bytes.Buffer, value string) {
	encoder := json.NewEncoder(out)
	encoder.SetEscapeHTML(false)
	// Encoding a string into memory cannot fail.
	_ = encoder.Encode(value)
	out.Truncate(out.Len() - 1)
}
