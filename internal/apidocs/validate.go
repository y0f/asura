package apidocs

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
)

// CheckResponse compares a response body with the specification. It reports
// every difference, including fields the specification does not mention.
func (s *Spec) CheckResponse(operationID string, status int, body []byte) []string {
	for _, op := range s.Operations() {
		if op.ID != operationID {
			continue
		}
		response, ok := op.Responses.Get(strconv.Itoa(status))
		if !ok {
			return []string{fmt.Sprintf("status %d is not documented", status)}
		}
		media, ok := response.Content.Get("application/json")
		switch {
		case !ok && len(response.Content) == 0 && len(body) > 0:
			return []string{"a body is not documented"}
		case !ok:
			return nil
		}
		return s.validate(media.Schema, body)
	}
	return []string{"unknown operation " + operationID}
}

func (s *Spec) validate(schema *Schema, body []byte) []string {
	var value any
	if err := json.Unmarshal(body, &value); err != nil {
		return []string{"not JSON: " + err.Error()}
	}
	return s.mismatches(schema, value, "$")
}

func (s *Spec) mismatches(schema *Schema, value any, at string) []string {
	schema = s.resolve(schema)
	if len(schema.OneOf) > 0 {
		var all []string
		for _, option := range schema.OneOf {
			found := s.mismatches(option, value, at)
			if len(found) == 0 {
				return nil
			}
			all = append(all, found...)
		}
		return all
	}
	kind := jsonKind(value)
	if len(schema.Type) > 0 && !slices.ContainsFunc(schema.Type, func(want string) bool {
		return want == kind || want == "number" && kind == "integer"
	}) {
		if kind == "integer" {
			kind = "number"
		}
		return []string{fmt.Sprintf("%s: %s, want %s", at, kind, schema.Type[0])}
	}
	if text, ok := value.(string); ok && len(schema.Enum) > 0 && !slices.Contains(schema.Enum, text) {
		return []string{fmt.Sprintf("%s: %q is not a documented value", at, text)}
	}
	var problems []string
	switch value := value.(type) {
	case []any:
		if schema.Items == nil {
			break
		}
		for i, item := range value {
			problems = append(problems, s.mismatches(schema.Items, item, fmt.Sprintf("%s[%d]", at, i))...)
		}
	case map[string]any:
		for _, name := range schema.Required {
			if _, ok := value[name]; !ok {
				problems = append(problems, at+"."+name+": missing")
			}
		}
		if len(schema.Properties) == 0 {
			break
		}
		for name, child := range value {
			property, ok := schema.Properties.Get(name)
			if !ok {
				problems = append(problems, at+"."+name+": not documented")
				continue
			}
			problems = append(problems, s.mismatches(property, child, at+"."+name)...)
		}
	}
	slices.Sort(problems)
	return problems
}

func jsonKind(value any) string {
	switch value := value.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case string:
		return "string"
	case float64:
		if value == float64(int64(value)) {
			return "integer"
		}
		return "number"
	case []any:
		return "array"
	}
	return "object"
}
