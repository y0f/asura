package assertion

import "strconv"

type Assertion struct {
	Type     string `json:"type"`
	Operator string `json:"operator"`
	Target   string `json:"target"`
	Value    string `json:"value"`
	Degraded bool   `json:"degraded"`
}

type ConditionGroup struct {
	Operator   string      `json:"operator"`
	Conditions []Assertion `json:"conditions"`
}

type ConditionSet struct {
	Operator string           `json:"operator"`
	Groups   []ConditionGroup `json:"groups"`
}

// ResponseLimit is the response time in milliseconds above which a check no
// longer passes, or 0 without one. A condition with an alternative sets none.
func (s ConditionSet) ResponseLimit() int64 {
	if s.Operator == "or" && len(s.Groups) > 1 {
		return 0
	}
	var limit int64
	for _, group := range s.Groups {
		if group.Operator == "or" && len(group.Conditions) > 1 {
			continue
		}
		for _, c := range group.Conditions {
			if c.Type != "response_time" || (c.Operator != "lt" && c.Operator != "lte") {
				continue
			}
			if value, err := strconv.ParseInt(c.Value, 10, 64); err == nil && value > 0 && (limit == 0 || value < limit) {
				limit = value
			}
		}
	}
	return limit
}

type AssertionResult struct {
	Pass     bool
	Degraded bool
	Message  string
	Details  []AssertionDetail
}

type AssertionDetail struct {
	Assertion Assertion
	Pass      bool
	Actual    string
	Message   string
}
