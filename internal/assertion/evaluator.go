package assertion

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// maxEvaluationTime keeps the conditions of one check from using a processor
// for longer than the shortest interval.
const maxEvaluationTime = 5 * time.Second

func Evaluate(assertionsJSON json.RawMessage, statusCode int, body string,
	headers map[string][]string, responseTimeMs int64, certExpiry *int64, dnsRecords []string) AssertionResult {

	cs, err := Parse(assertionsJSON)
	if err != nil {
		return AssertionResult{Message: err.Error()}
	}

	deadline := time.Now().Add(maxEvaluationTime)
	var allDetails []AssertionDetail
	var groupPasses []bool
	var messages []string
	hardFailure := false

	for _, g := range cs.Groups {
		gr := evalGroup(g, deadline, statusCode, body, headers, responseTimeMs, certExpiry, dnsRecords)
		allDetails = append(allDetails, gr.Details...)
		groupPasses = append(groupPasses, gr.Pass)
		if !gr.Pass && gr.Message != "" {
			messages = append(messages, gr.Message)
		}
		if !gr.Pass && !gr.Degraded {
			hardFailure = true
		}
	}

	if time.Now().After(deadline) {
		return AssertionResult{Message: "the conditions took too long to check"}
	}
	pass := combinePasses(groupPasses, cs.Operator)
	return AssertionResult{
		Pass:     pass,
		Degraded: !pass && !hardFailure,
		Message:  strings.Join(messages, "; "),
		Details:  allDetails,
	}
}

func evalGroup(g ConditionGroup, deadline time.Time, statusCode int, body string,
	headers map[string][]string, responseTimeMs int64, certExpiry *int64, dnsRecords []string) AssertionResult {

	if !validLogic(g.Operator) {
		return AssertionResult{Message: "invalid assertion group operator"}
	}
	if len(g.Conditions) == 0 {
		return AssertionResult{Pass: true}
	}

	var details []AssertionDetail
	var condPasses []bool
	var messages []string
	hardFailure := false

	for _, a := range g.Conditions {
		if time.Now().After(deadline) {
			break
		}
		detail := evaluateSingle(a, deadline, statusCode, body, headers, responseTimeMs, certExpiry, dnsRecords)
		details = append(details, detail)
		condPasses = append(condPasses, detail.Pass)
		if !detail.Pass {
			if !a.Degraded {
				hardFailure = true
			}
			if detail.Message != "" {
				messages = append(messages, detail.Message)
			}
		}
	}

	pass := combinePasses(condPasses, g.Operator)
	return AssertionResult{
		Pass:     pass,
		Degraded: !pass && !hardFailure,
		Message:  strings.Join(messages, "; "),
		Details:  details,
	}
}

func validLogic(operator string) bool {
	return operator == "" || operator == "and" || operator == "or"
}

func combinePasses(passes []bool, operator string) bool {
	if len(passes) == 0 {
		return true
	}
	if operator == "or" {
		for _, p := range passes {
			if p {
				return true
			}
		}
		return false
	}
	for _, p := range passes {
		if !p {
			return false
		}
	}
	return true
}

func evaluateSingle(a Assertion, deadline time.Time, statusCode int, body string,
	headers map[string][]string, responseTimeMs int64, certExpiry *int64, dnsRecords []string) AssertionDetail {

	switch a.Type {
	case "status_code":
		return evalStatusCode(a, statusCode)
	case "body_contains":
		return evalBodyContains(a, body)
	case "body_regex":
		return evalBodyRegex(a, body, deadline)
	case "json_path":
		return evalJSONPath(a, body)
	case "header":
		return evalHeader(a, headers)
	case "response_time":
		return evalResponseTime(a, responseTimeMs)
	case "cert_expiry":
		return evalCertExpiry(a, certExpiry)
	case "dns_record":
		return evalDNSRecord(a, dnsRecords)
	default:
		return AssertionDetail{
			Assertion: a,
			Pass:      false,
			Message:   fmt.Sprintf("unknown assertion type: %s", a.Type),
		}
	}
}

func evalStatusCode(a Assertion, statusCode int) AssertionDetail {
	expected, err := strconv.Atoi(a.Value)
	actual := strconv.Itoa(statusCode)
	pass := err == nil && compareInt(statusCode, expected, a.Operator)
	msg := ""
	if !pass {
		msg = fmt.Sprintf("status_code: expected %s %s, got %d", a.Operator, a.Value, statusCode)
	}
	return AssertionDetail{Assertion: a, Pass: pass, Actual: actual, Message: msg}
}

func evalBodyContains(a Assertion, body string) AssertionDetail {
	pass := false
	switch a.Operator {
	case "contains", "":
		pass = strings.Contains(body, a.Value)
	case "not_contains":
		pass = !strings.Contains(body, a.Value)
	}
	msg := ""
	if !pass {
		msg = fmt.Sprintf("body_contains: %s %q failed", a.Operator, truncate(a.Value, 50))
	}
	return AssertionDetail{Assertion: a, Pass: pass, Message: msg}
}

func evalBodyRegex(a Assertion, body string, deadline time.Time) AssertionDetail {
	re, err := compileRegex(a.Value)
	if err != nil {
		return AssertionDetail{
			Assertion: a, Pass: false,
			Message: fmt.Sprintf("body_regex: invalid pattern: %v", err),
		}
	}
	pass := false
	switch a.Operator {
	case "matches", "":
		pass = re.match(body, deadline)
	case "not_matches":
		pass = !re.match(body, deadline)
	}
	msg := ""
	if !pass {
		msg = fmt.Sprintf("body_regex: pattern %q %s failed", truncate(a.Value, 50), a.Operator)
	}
	return AssertionDetail{Assertion: a, Pass: pass, Message: msg}
}

func evalJSONPath(a Assertion, body string) AssertionDetail {
	val, err := walkJSONPath(body, a.Target)
	if err != nil {
		if a.Operator == "exists" {
			return AssertionDetail{
				Assertion: a, Pass: false, Actual: "",
				Message: fmt.Sprintf("json_path: %s does not exist", a.Target),
			}
		}
		return AssertionDetail{
			Assertion: a, Pass: false,
			Message: fmt.Sprintf("json_path: %v", err),
		}
	}

	actual, spellings := jsonText(val), []string(nil)
	if val == nil {
		// Conditions had to write null as Go prints it.
		actual, spellings = "null", []string{"<nil>"}
	}

	if a.Operator == "exists" {
		return AssertionDetail{Assertion: a, Pass: true, Actual: actual}
	}

	pass := compareStrings(append(spellings, actual), a.Value, a.Operator)
	msg := ""
	if !pass {
		msg = fmt.Sprintf("json_path %s: expected %s %s, got %s", a.Target, a.Operator, a.Value, truncate(actual, 100))
	}
	return AssertionDetail{Assertion: a, Pass: pass, Actual: actual, Message: msg}
}

func evalHeader(a Assertion, headers map[string][]string) AssertionDetail {
	headerName := a.Target
	values, exists := headers[headerName]
	if !exists {
		// Try case-insensitive
		for k, v := range headers {
			if strings.EqualFold(k, headerName) {
				values = v
				exists = true
				break
			}
		}
	}

	actual := strings.Join(values, ", ")
	if a.Operator == "exists" {
		pass := exists
		msg := ""
		if !pass {
			msg = fmt.Sprintf("header: %s does not exist", headerName)
		}
		return AssertionDetail{Assertion: a, Pass: pass, Actual: actual, Message: msg}
	}

	if !exists {
		return AssertionDetail{
			Assertion: a, Pass: false,
			Message: fmt.Sprintf("header: %s not found", headerName),
		}
	}

	pass := compareStrings(values, a.Value, a.Operator)
	msg := ""
	if !pass {
		msg = fmt.Sprintf("header %s: expected %s %s, got %s", headerName, a.Operator, a.Value, truncate(actual, 100))
	}
	return AssertionDetail{Assertion: a, Pass: pass, Actual: actual, Message: msg}
}

func evalResponseTime(a Assertion, responseTimeMs int64) AssertionDetail {
	expected, err := strconv.ParseInt(a.Value, 10, 64)
	actual := strconv.FormatInt(responseTimeMs, 10)
	pass := err == nil && compareInt64(responseTimeMs, expected, a.Operator)
	msg := ""
	if !pass {
		msg = fmt.Sprintf("response_time: expected %s %sms, got %dms", a.Operator, a.Value, responseTimeMs)
	}
	return AssertionDetail{Assertion: a, Pass: pass, Actual: actual, Message: msg}
}

func evalCertExpiry(a Assertion, certExpiry *int64) AssertionDetail {
	if certExpiry == nil {
		return AssertionDetail{
			Assertion: a, Pass: false,
			Message: "cert_expiry: no certificate expiry data",
		}
	}

	// Value is in days
	expectedDays, err := strconv.ParseInt(a.Value, 10, 64)
	left := *certExpiry - _nowFunc().Unix()
	daysUntilExpiry := left / 86400
	if left%86400 < 0 {
		daysUntilExpiry-- // Expired for part of a day is not zero days left.
	}
	actual := strconv.FormatInt(daysUntilExpiry, 10)

	pass := err == nil && compareInt64(daysUntilExpiry, expectedDays, a.Operator)
	msg := ""
	if !pass {
		msg = fmt.Sprintf("cert_expiry: expected %s %s days, got %d days", a.Operator, a.Value, daysUntilExpiry)
	}
	return AssertionDetail{Assertion: a, Pass: pass, Actual: actual, Message: msg}
}

func evalDNSRecord(a Assertion, dnsRecords []string) AssertionDetail {
	actual := strings.Join(dnsRecords, ", ")

	switch a.Operator {
	case "contains", "":
		for _, r := range dnsRecords {
			if strings.Contains(r, a.Value) {
				return AssertionDetail{Assertion: a, Pass: true, Actual: actual}
			}
		}
		return AssertionDetail{
			Assertion: a, Pass: false, Actual: actual,
			Message: fmt.Sprintf("dns_record: %q not found in records", a.Value),
		}
	case "eq":
		for _, r := range dnsRecords {
			if r == a.Value {
				return AssertionDetail{Assertion: a, Pass: true, Actual: actual}
			}
		}
		return AssertionDetail{
			Assertion: a, Pass: false, Actual: actual,
			Message: fmt.Sprintf("dns_record: %q not found (exact match)", a.Value),
		}
	default:
		return AssertionDetail{
			Assertion: a, Pass: false,
			Message: fmt.Sprintf("dns_record: unsupported operator %s", a.Operator),
		}
	}
}

// DecodeJSON decodes a document, keeping its numbers as written: a float64
// cannot hold every identifier beyond 2^53.
func DecodeJSON(text string) (any, error) {
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("more than one JSON value")
	}
	return value, nil
}

// FormatNumber returns an integer as it was written, and any other number
// without an exponent or trailing zeros.
func FormatNumber(n json.Number) string {
	if !strings.ContainsAny(n.String(), ".eE") {
		return n.String()
	}
	f, err := n.Float64()
	if err != nil {
		return n.String()
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}

func jsonText(value any) string {
	if n, ok := value.(json.Number); ok {
		return FormatNumber(n)
	}
	return fmt.Sprintf("%v", withFloats(value))
}

// withFloats keeps the text of objects and arrays, which existing conditions
// compare with, the way it was before numbers were decoded exactly.
func withFloats(value any) any {
	switch v := value.(type) {
	case json.Number:
		if f, err := v.Float64(); err == nil {
			return f
		}
	case map[string]any:
		for key, member := range v {
			v[key] = withFloats(member)
		}
	case []any:
		for i, member := range v {
			v[i] = withFloats(member)
		}
	}
	return value
}

// walkJSONPath walks a JSON document using dot notation with array indexing.
// Examples: "status", "data.name", "items[0].id", "nested.list[2].value"
func walkJSONPath(jsonStr string, path string) (any, error) {
	root, err := DecodeJSON(jsonStr)
	if err != nil {
		return nil, fmt.Errorf("invalid JSON body")
	}

	parts := splitPath(path)
	current := root

	for _, part := range parts {
		key, indices, err := parsePathPart(part)
		if err != nil {
			return nil, err
		}

		if key != "" {
			obj, ok := current.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("expected object at %s", key)
			}
			val, exists := obj[key]
			if !exists {
				return nil, fmt.Errorf("key %s not found", key)
			}
			current = val
		}

		for _, idx := range indices {
			arr, ok := current.([]any)
			if !ok {
				return nil, fmt.Errorf("expected array at index %d", idx)
			}
			if idx < 0 || idx >= len(arr) {
				return nil, fmt.Errorf("index %d out of range (len=%d)", idx, len(arr))
			}
			current = arr[idx]
		}
	}

	return current, nil
}

// splitPath splits "a.b[0].c" into ["a", "b[0]", "c"]
func splitPath(path string) []string {
	return strings.FieldsFunc(path, func(r rune) bool { return r == '.' })
}

// parsePathPart parses "name[0][1]" into ("name", []int{0, 1}, nil) or
// "name" into ("name", nil, nil). Malformed bracket segments return an error.
func parsePathPart(part string) (string, []int, error) {
	bracketIdx := strings.Index(part, "[")
	if bracketIdx == -1 {
		return part, nil, nil
	}

	key := part[:bracketIdx]
	rest := part[bracketIdx:]

	var indices []int
	for rest != "" {
		if rest[0] != '[' {
			return "", nil, fmt.Errorf("malformed path segment %q", part)
		}
		closeIdx := strings.IndexByte(rest, ']')
		if closeIdx == -1 {
			return "", nil, fmt.Errorf("malformed path segment %q: missing ']'", part)
		}
		idx, err := strconv.Atoi(rest[1:closeIdx])
		if err != nil {
			return "", nil, fmt.Errorf("malformed array index in %q", part)
		}
		indices = append(indices, idx)
		rest = rest[closeIdx+1:]
	}

	return key, indices, nil
}

func compareInt(actual, expected int, op string) bool {
	switch op {
	case "eq", "":
		return actual == expected
	case "neq":
		return actual != expected
	case "gt":
		return actual > expected
	case "lt":
		return actual < expected
	case "gte":
		return actual >= expected
	case "lte":
		return actual <= expected
	default:
		return false
	}
}

func compareInt64(actual, expected int64, op string) bool {
	switch op {
	case "eq", "":
		return actual == expected
	case "neq":
		return actual != expected
	case "gt":
		return actual > expected
	case "lt":
		return actual < expected
	case "gte":
		return actual >= expected
	case "lte":
		return actual <= expected
	default:
		return false
	}
}

// compareStrings compares a target that has more than one value. One of them
// must match, or none may for an operator that rules a value out.
func compareStrings(values []string, expected, op string) bool {
	rulesOut := op == "neq" || op == "not_contains"
	for _, value := range values {
		if compareString(value, expected, op) != rulesOut {
			return !rulesOut
		}
	}
	return rulesOut
}

func compareString(actual, expected, op string) bool {
	switch op {
	case "eq", "":
		return actual == expected
	case "neq":
		return actual != expected
	case "contains":
		return strings.Contains(actual, expected)
	case "not_contains":
		return !strings.Contains(actual, expected)
	case "gt", "lt", "gte", "lte":
		if a, err := strconv.ParseInt(actual, 10, 64); err == nil {
			if e, err := strconv.ParseInt(expected, 10, 64); err == nil {
				return compareInt64(a, e, op)
			}
		}
		a, aErr := strconv.ParseFloat(actual, 64)
		e, eErr := strconv.ParseFloat(expected, 64)
		if aErr != nil || eErr != nil || math.IsNaN(a) || math.IsNaN(e) || math.IsInf(a, 0) || math.IsInf(e, 0) {
			return false
		}
		switch op {
		case "gt":
			return a > e
		case "lt":
			return a < e
		case "gte":
			return a >= e
		default:
			return a <= e
		}
	default:
		return false
	}
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	for max > 0 && !utf8.RuneStart(s[max]) {
		max--
	}
	return s[:max] + "..."
}

// _nowFunc allows overriding time in tests.
var _nowFunc = time.Now
