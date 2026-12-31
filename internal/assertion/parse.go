package assertion

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"

	"github.com/y0f/asura/v4/internal/jsonutil"
)

// MaxGroups limits a set and MaxConditions each of its groups.
const (
	MaxGroups     = 100
	MaxConditions = 100
)

var (
	comparisons = []string{"eq", "neq", "gt", "lt", "gte", "lte"}
	valueTests  = append(slices.Clone(comparisons), "contains", "not_contains", "exists")

	// Operators lists what each type of condition can test, its default first.
	Operators = map[string][]string{
		"status_code":   comparisons,
		"response_time": comparisons,
		"cert_expiry":   comparisons,
		"body_contains": {"contains", "not_contains"},
		"body_regex":    {"matches", "not_matches"},
		"json_path":     valueTests,
		"header":        valueTests,
		"dns_record":    {"contains", "eq"},
	}
)

// ConditionError says which condition is invalid, counting from 0.
type ConditionError struct {
	Group, Condition int
	Message          string
}

func (e *ConditionError) Error() string { return e.Message }

// Parse validates the complete configuration before evaluation. Invalid rules
// cannot be hidden by a passing sibling in an OR group. Writes and runtime
// checks share the same limits and schema, including legacy stored input.
func Parse(raw json.RawMessage) (ConditionSet, error) {
	trimmed := bytes.TrimSpace(raw)
	var set ConditionSet
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("[]")) || bytes.Equal(trimmed, []byte("null")) {
		return set, nil
	}
	if err := jsonutil.DecodeObject(raw, &set, 1<<20); err != nil {
		return ConditionSet{}, fmt.Errorf("assertions must be a valid condition set object")
	}
	if err := validateConditions(set); err != nil {
		return ConditionSet{}, err
	}
	return set, nil
}

func validateConditions(set ConditionSet) error {
	if !validLogic(set.Operator) || len(set.Groups) > MaxGroups {
		return fmt.Errorf("assertion groups/operator exceed supported limits")
	}
	patterns := 0
	for g, group := range set.Groups {
		if !validLogic(group.Operator) || len(group.Conditions) > MaxConditions {
			return fmt.Errorf("assertion conditions/operator exceed supported limits")
		}
		for c, condition := range group.Conditions {
			invalid := func(message string) error { return &ConditionError{Group: g, Condition: c, Message: message} }
			operators, known := Operators[condition.Type]
			if !known {
				return invalid("unknown assertion type")
			}
			switch condition.Type {
			case "status_code", "response_time", "cert_expiry":
				if _, err := strconv.ParseInt(condition.Value, 10, 64); err != nil {
					return invalid("numeric assertion requires an integer value")
				}
			case "body_regex":
				pattern, err := compileRegex(condition.Value)
				if err == nil {
					patterns += pattern.size
				}
				if errors.Is(err, errPatternSize) || patterns > maxPatternSize {
					return invalid("assertion regular expressions are too large")
				}
				if err != nil {
					return invalid("invalid assertion regular expression")
				}
			case "header", "json_path":
				if condition.Target == "" {
					return invalid("header/JSON assertion target is required")
				}
				if slices.Contains([]string{"gt", "lt", "gte", "lte"}, condition.Operator) {
					value, err := strconv.ParseFloat(condition.Value, 64)
					if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
						return invalid("numeric header/JSON assertion requires a finite number")
					}
				}
			}
			if condition.Operator != "" && !slices.Contains(operators, condition.Operator) {
				return invalid("unsupported assertion operator")
			}
		}
	}
	return nil
}
