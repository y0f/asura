package checker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/y0f/asura/v4/internal/assertion"
	"github.com/y0f/asura/v4/internal/model"
)

type HTTPMultiChecker struct {
	AllowPrivate bool
}

const (
	maxMultiSettings = 1 << 20
	maxMultiURL      = 8 << 10
	maxMultiHeaders  = 64 << 10 // Combined names and values per request.
	maxMultiBody     = 1 << 20

	maxMultiRedirects = 10
)

var errExpansionLimit = errors.New("expanded value exceeds limit")

func (c *HTTPMultiChecker) Type() string { return "http_multi" }

func (c *HTTPMultiChecker) Check(ctx context.Context, monitor *model.Monitor) (*Result, error) {
	if len(monitor.Settings) > maxMultiSettings {
		return &Result{Status: "down", Message: "multi-step settings exceed 1 MiB"}, nil
	}
	settings, err := decodeSettings[model.MultiStepHTTPSettings](monitor)
	if err != nil {
		return invalidSettings(err), nil
	}
	if len(settings.Steps) == 0 {
		return &Result{Status: "down", Message: "no steps defined"}, nil
	}
	if len(settings.Steps) > 5 {
		return &Result{Status: "down", Message: "max 5 steps allowed"}, nil
	}

	timeout := time.Duration(monitor.Timeout) * time.Second
	run := multiStepRun{
		client: &http.Client{
			Timeout:       timeout,
			Transport:     &http.Transport{DialContext: directDialer(timeout, c.AllowPrivate), MaxResponseHeaderBytes: maxResponseHeaderBytes},
			CheckRedirect: redirectPolicy(maxMultiRedirects),
		},
		vars: make(map[string]string),
	}
	// The transport is per check: keep connections alive across steps, then
	// release them so idle conns and their goroutines do not accumulate.
	defer run.client.CloseIdleConnections()

	for i, step := range settings.Steps {
		name := step.Name
		if name == "" {
			name = fmt.Sprintf("Step %d", i+1)
		}
		failure := run.step(ctx, step)
		if failure == "" {
			failure = stepStatusFailure(monitor, settings.Steps, i, run.statusCode)
		}
		if failure != "" {
			return &Result{
				Status:       "down",
				ResponseTime: run.elapsed,
				StatusCode:   run.statusCode,
				Message:      name + ": " + failure,
			}, nil
		}
	}

	return &Result{
		Status:       "up",
		ResponseTime: run.elapsed,
		StatusCode:   run.statusCode,
		Message:      fmt.Sprintf("all %d steps passed", len(settings.Steps)),
	}, nil
}

// stepStatusFailure applies status_code assertions to the last step only: its
// status is the one the check reports.
func stepStatusFailure(monitor *model.Monitor, steps []model.HTTPStep, i, code int) string {
	if i < len(steps)-1 {
		monitor = &model.Monitor{}
	}
	return statusFailure(monitor, code, steps[i].ExpectedStatus)
}

// multiStepRun is the state carried from one step of a check to the next.
type multiStepRun struct {
	client     *http.Client
	vars       map[string]string
	elapsed    int64 // milliseconds over all steps
	statusCode int   // of the latest step, 0 without a response
}

// step sends one request and stores the variable it extracts. It returns why
// the request failed, or "".
func (r *multiStepRun) step(ctx context.Context, step model.HTTPStep) string {
	r.statusCode = 0
	req, err := r.request(ctx, step)
	if err != nil {
		return err.Error()
	}

	start := time.Now()
	resp, err := r.client.Do(req)
	r.elapsed += time.Since(start).Milliseconds()
	if err != nil {
		return fmt.Sprintf("request failed: %v", requestError(err))
	}
	defer resp.Body.Close()
	r.statusCode = resp.StatusCode

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyRead))
	if err != nil {
		return fmt.Sprintf("response body read failed: %v", err)
	}
	if step.ExtractVar != "" {
		if val := extractVariable(ctx, string(body), step.ExtractRegex, step.ExtractJSON); val != "" {
			r.vars[step.ExtractVar] = val
		}
	}
	return ""
}

// request builds a step's request from the variables extracted so far. Errors
// never quote expanded values, which can be credentials.
func (r *multiStepRun) request(ctx context.Context, step model.HTTPStep) (*http.Request, error) {
	tooLarge := func(field string) error {
		return fmt.Errorf("expanded %s exceed request size limits", field)
	}
	target, err := interpolateVars(step.URL, r.vars, maxMultiURL)
	if err != nil {
		return nil, tooLarge("URL bytes")
	}
	body, err := interpolateVars(step.Body, r.vars, maxMultiBody)
	if err != nil {
		return nil, tooLarge("body bytes")
	}
	method := step.Method
	if method == "" {
		method = "GET"
	}
	req, err := http.NewRequestWithContext(ctx, method, target, strings.NewReader(body))
	if err != nil {
		return nil, errors.New("invalid request method or URL")
	}
	remaining := maxMultiHeaders
	for k, v := range step.Headers {
		if len(k) > remaining {
			return nil, tooLarge("header bytes")
		}
		remaining -= len(k)
		value, err := interpolateVars(v, r.vars, remaining)
		if err != nil {
			return nil, tooLarge("header bytes")
		}
		remaining -= len(value)
		setRequestHeader(req, k, value)
	}
	return req, nil
}

// interpolateVars expands only placeholders in the original text. Extracted
// response bytes are data, never a second template. Check the budget before
// copying each segment so a small template cannot allocate an enormous result.
func interpolateVars(s string, vars map[string]string, limit int) (string, error) {
	if len(vars) == 0 || !strings.Contains(s, "{{") {
		if len(s) > limit {
			return "", errExpansionLimit
		}
		return s, nil
	}
	var out strings.Builder
	appendBounded := func(value string) bool {
		if len(value) > limit-out.Len() {
			return false
		}
		out.WriteString(value)
		return true
	}
	for len(s) > 0 {
		start := strings.Index(s, "{{")
		if start < 0 {
			if !appendBounded(s) {
				return "", errExpansionLimit
			}
			break
		}
		end := strings.Index(s[start+2:], "}}")
		if end < 0 {
			if !appendBounded(s) {
				return "", errExpansionLimit
			}
			break
		}
		end += start + 2
		if !appendBounded(s[:start]) {
			return "", errExpansionLimit
		}
		value, found := vars[s[start+2:end]]
		if !found {
			value = s[start : end+2]
		}
		if !appendBounded(value) {
			return "", errExpansionLimit
		}
		s = s[end+2:]
	}
	return out.String(), nil
}

func extractVariable(ctx context.Context, body, regexPattern, jsonPath string) string {
	if regexPattern != "" {
		pattern, err := assertion.CompilePattern(regexPattern)
		if err != nil {
			return ""
		}
		deadline, _ := ctx.Deadline() // Every check has one.
		matches := pattern.Submatch(body, deadline)
		if len(matches) > 1 {
			return matches[1]
		}
		if len(matches) > 0 {
			return matches[0]
		}
		return ""
	}

	if jsonPath != "" {
		return extractJSONPath(body, jsonPath)
	}

	return ""
}

func extractJSONPath(body, path string) string {
	parts := strings.Split(path, ".")
	current, err := assertion.DecodeJSON(body)
	if err != nil {
		return ""
	}

	for _, part := range parts {
		m, ok := current.(map[string]any)
		if !ok {
			return ""
		}
		current, ok = m[part]
		if !ok {
			return ""
		}
	}

	switch v := current.(type) {
	case string:
		return v
	case json.Number:
		return assertion.FormatNumber(v)
	case bool:
		return fmt.Sprintf("%t", v)
	default:
		b, _ := json.Marshal(v)
		return string(b)
	}
}
