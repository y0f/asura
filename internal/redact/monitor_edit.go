package redact

import (
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/y0f/asura/v4/internal/assertion"
	"github.com/y0f/asura/v4/internal/storage"
)

// Payloads can carry arbitrary credentials; their contents cannot be safely
// classified by a key-name heuristic. Read paths hide the complete value.
var monitorPayloadKeys = []string{"body", "send_data", "send_message", "expect_data", "expect_reply", "expect_message", "expect_banner"}

// URLOrigin exposes no userinfo, path, query or fragment. Even a URL path may
// contain a bearer token. Invalid or dynamic URLs have no safe static origin.
func URLOrigin(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.Opaque != "" || !slices.Contains([]string{"http", "https", "ws", "wss"}, u.Scheme) {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

// MonitorTarget is the shared projection for API, lists, details and forms.
// Command targets are legacy free text; the executable has its own setting.
func MonitorTarget(kind, target string) string {
	switch kind {
	case "http", "http_multi", "websocket":
		return URLOrigin(target)
	case "command":
		return ""
	case "manual", "heartbeat":
		if target == kind {
			return target
		}
	case "docker":
		if safeHostIdentifier(target) && !strings.Contains(target, "..") {
			return target
		}
	case "tcp", "udp", "dns", "domain", "icmp", "tls", "grpc", "mqtt", "smtp", "ssh", "redis", "postgresql":
		if net.ParseIP(target) != nil || safeHostIdentifier(target) {
			return target
		}
		host, port, err := net.SplitHostPort(target)
		if err == nil && (net.ParseIP(host) != nil || safeHostIdentifier(host)) {
			number, err := strconv.Atoi(port)
			if err == nil && number > 0 && number <= 65535 {
				return target
			}
		}
	}
	return ""
}

func safeHostIdentifier(host string) bool {
	if host == "" || len(host) > 253 {
		return false
	}
	for _, char := range host {
		if !(char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' || char == '-' || char == '_' || char == '.') {
			return false
		}
	}
	return true
}

func mergeURL(submitted, stored, projection string, clear bool) (string, bool) {
	if !clear && stored != "" && (submitted == "" || submitted == projection) {
		return stored, stored != projection
	}
	return submitted, false
}

// MergeMonitorEdit prepares a complete credential-safe edit without changing
// either argument on failure. Blank/omitted private fields retain the current
// transaction's values; explicit clear paths remove them. An unchanged URL
// origin retains the whole saved URL unless that URL's path is explicitly
// cleared. Retaining a hidden credential never authorizes a new recipient.
func MergeMonitorEdit(next, old *storage.Monitor, secretKeys []string, clear map[string]bool, canRetarget bool) error {
	if next.Type != old.Type {
		return nil
	}
	normalizedClear := make(map[string]bool, len(clear))
	for path, remove := range clear {
		if strings.EqualFold(path, "headers.Host") {
			path = "headers.Host"
		}
		normalizedClear[strings.ToLower(path)] = remove
	}
	clear = normalizedClear
	prev, err := settingsObject(old.Settings, true)
	if err != nil {
		return err
	}
	omitted := len(next.Settings) == 0
	raw := next.Settings
	if omitted {
		raw = old.Settings
	}
	input, err := settingsObject(raw, omitted)
	if err != nil {
		return err
	}
	for _, object := range []map[string]any{prev, input} {
		if err := checkMonitorPrivateContainers(object); err != nil {
			return err
		}
		normalizeHostHeader(object)
	}
	prepared := *next
	if clear["assertions"] {
		prepared.Assertions = json.RawMessage(`[]`)
	} else {
		present, err := hasAssertions(next.Assertions)
		if err != nil {
			return err
		}
		if !present {
			prepared.Assertions = slices.Clone(old.Assertions)
		}
	}
	var retainedTarget bool
	prepared.Target, retainedTarget = mergeURL(next.Target, old.Target, MonitorTarget(old.Type, old.Target), clear["target"])
	proxyChanged := !sameID(prepared.ProxyID, old.ProxyID)
	hostChanged := requestHost(&prepared, input, prev, clear) != requestHost(old, prev, nil, nil)
	agentGained := gainsAgent(&prepared, old)
	// Only the steps of a multi-step check say where it sends credentials,
	// but an agent also receives its target.
	usesTarget := next.Type != "http_multi"
	if retainedTarget && (agentGained || usesTarget && (proxyChanged || hostChanged)) && !canRetarget {
		return credentialDestinationError()
	}
	oldOAuth, err := settingString(prev, "oauth2_token_url")
	if err != nil {
		return err
	}
	newOAuth, err := settingString(input, "oauth2_token_url")
	if err != nil {
		return err
	}
	if omitted && clear["oauth2_token_url"] {
		newOAuth = ""
	}
	resolvedOAuth, retainedOAuth := mergeURL(newOAuth, oldOAuth, URLOrigin(oldOAuth), clear["oauth2_token_url"])
	if omitted && oldOAuth != "" && oldOAuth != URLOrigin(oldOAuth) && !clear["oauth2_token_url"] {
		retainedOAuth = true
	}
	if resolvedOAuth != "" || oldOAuth != "" {
		input["oauth2_token_url"] = resolvedOAuth
	}
	if retainedOAuth && (proxyChanged || hostChanged || agentGained || prepared.Target != old.Target) && !canRetarget {
		return credentialDestinationError()
	}
	changed := usesTarget && prepared.Target != old.Target || proxyChanged || hostChanged || resolvedOAuth != oldOAuth
	merge := monitorPrivateMerge{clear: clear, canRetarget: canRetarget, retainedPrivate: usesTarget && retainedTarget || retainedOAuth, agentGained: agentGained}
	for _, key := range secretKeys {
		if err := merge.stringField(input, prev, key, key, omitted, changed); err != nil {
			return err
		}
	}
	// Agents never receive the fields above, but do receive all others.
	changed = changed || agentGained
	for _, key := range monitorPayloadKeys {
		if err := merge.stringField(input, prev, key, key, omitted, changed); err != nil {
			return err
		}
	}
	oldCommand, err := settingString(prev, "command")
	if err != nil {
		return err
	}
	newCommand, err := settingString(input, "command")
	if err != nil {
		return err
	}
	if err := merge.args(input, prev, omitted, changed || newCommand != oldCommand); err != nil {
		return err
	}
	if err := merge.headers(input, prev, "", omitted, changed); err != nil {
		return err
	}
	if err := merge.steps(input, prev, omitted, changed); err != nil {
		return err
	}
	if next.Type == "http_multi" && merge.retainedPrivate && !canRetarget && !samePrivateStepFlow(input["steps"], prev["steps"]) {
		return fmt.Errorf("changing a multi-step request chain requires replacing or clearing saved private fields")
	}
	prepared.Settings, err = json.Marshal(input)
	if err != nil {
		return err
	}
	*next = prepared
	return nil
}

// HoldsCredentials reports whether MergeMonitorEdit refuses to send m through
// another proxy without entering its private fields again.
func HoldsCredentials(m *storage.Monitor) bool {
	var otherProxy int64
	return refusesMove(m, storage.Monitor{ProxyID: &otherProxy})
}

// HoldsAgentCredentials is HoldsCredentials for another agent, which receives
// fewer of the private fields.
func HoldsAgentCredentials(m *storage.Monitor) bool {
	return refusesMove(m, storage.Monitor{AgentEnabled: true, AgentIDs: []int64{0}})
}

func refusesMove(m *storage.Monitor, next storage.Monitor) bool {
	next.Type, next.Target = m.Type, MonitorTarget(m.Type, m.Target)
	old := storage.Monitor{Type: m.Type, Target: m.Target, Settings: m.Settings}
	return MergeMonitorEdit(&next, &old, MonitorSecretKeys[m.Type], nil, false) != nil
}

// requestHost is the host that a request of m names in its Host header, which
// decides who reads it when several sites share an address. A blank header
// keeps the one in saved.
func requestHost(m *storage.Monitor, settings, saved map[string]any, clear map[string]bool) string {
	if m.Type != "http" && m.Type != "websocket" {
		return ""
	}
	host := hostHeader(settings)
	if clear["headers.host"] {
		host = ""
	} else if host == "" && hasHostHeader(settings) {
		host = hostHeader(saved)
	}
	if host == "" {
		if target, err := url.Parse(m.Target); err == nil {
			host = target.Host
		}
	}
	return lowerASCII(host)
}

// normalizeHostHeader gives a header that requests use as their Host that name.
// They compare names as Unicode, in which a long s equals an s, but saved headers
// are matched by their lower case.
func normalizeHostHeader(settings map[string]any) {
	headers, _ := settings["headers"].(map[string]any)
	for name, value := range headers {
		if strings.EqualFold(name, "Host") && strings.ToLower(name) != "host" {
			delete(headers, name)
			headers["Host"] = value
			return
		}
	}
}

func hostHeader(settings map[string]any) string {
	headers, _ := settings["headers"].(map[string]any)
	for name, value := range headers {
		if text, _ := value.(string); text != "" && strings.EqualFold(name, "Host") {
			return text
		}
	}
	return ""
}

func hasHostHeader(settings map[string]any) bool {
	headers, _ := settings["headers"].(map[string]any)
	for name := range headers {
		if strings.EqualFold(name, "Host") {
			return true
		}
	}
	return false
}

// lowerASCII leaves other letters alone: names that differ in their case may
// be different domains.
func lowerASCII(host string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, host)
}

// SameHost reports whether two host names reach the same host.
func SameHost(a, b string) bool { return lowerASCII(a) == lowerASCII(b) }

// gainsAgent reports whether next is sent to an agent that old was not.
func gainsAgent(next, old *storage.Monitor) bool {
	return next.AgentEnabled && slices.ContainsFunc(next.AgentIDs, func(id int64) bool {
		return !old.AgentEnabled || !slices.Contains(old.AgentIDs, id)
	})
}

func credentialDestinationError() error {
	return fmt.Errorf("changing the credential destination requires replacing or clearing saved credentials")
}

func hasAssertions(raw json.RawMessage) (bool, error) {
	conditions, err := assertion.Parse(raw)
	if err != nil {
		return false, err
	}
	for _, group := range conditions.Groups {
		if len(group.Conditions) > 0 {
			return true, nil
		}
	}
	return false, nil
}

// Validate private containers before redaction or identity matching. Invalid
// legacy containers must never be serialized unchanged, and the public five
// step limit also bounds the matching work before ordinary input validation.
func checkMonitorPrivateContainers(object map[string]any) error {
	if object["headers"] != nil {
		if _, ok := object["headers"].(map[string]any); !ok {
			return errAmbiguousSettings
		}
	}
	if object["steps"] == nil {
		return nil
	}
	steps, ok := object["steps"].([]any)
	if !ok {
		return errAmbiguousSettings
	}
	if len(steps) > 5 {
		return fmt.Errorf("multi-step settings must contain at most 5 steps")
	}
	for _, entry := range steps {
		step, ok := entry.(map[string]any)
		if !ok {
			return errAmbiguousSettings
		}
		if step["headers"] != nil {
			if _, ok := step["headers"].(map[string]any); !ok {
				return errAmbiguousSettings
			}
		}
	}
	return nil
}

func settingString(object map[string]any, key string) (string, error) {
	value := object[key]
	if value == nil {
		return "", nil
	}
	text, ok := value.(string)
	if !ok {
		return "", errAmbiguousSettings
	}
	return text, nil
}

type monitorPrivateMerge struct {
	clear           map[string]bool
	canRetarget     bool
	retainedPrivate bool
	agentGained     bool
}

func (m *monitorPrivateMerge) stringField(next, old map[string]any, key, path string, omitted, changed bool) error {
	previous, err := settingString(old, key)
	if err != nil {
		return err
	}
	submitted, err := settingString(next, key)
	if err != nil {
		return err
	}
	if m.clear[path] {
		next[key] = ""
	} else if previous != "" && (omitted || submitted == "") {
		if changed && !m.canRetarget {
			return credentialDestinationError()
		}
		m.retainedPrivate = true
		next[key] = previous
	}
	return nil
}

func (m *monitorPrivateMerge) args(next, old map[string]any, omitted, changed bool) error {
	arrays := make([][]any, 2)
	for i, object := range []map[string]any{old, next} {
		if object["args"] == nil {
			continue
		}
		value, ok := object["args"].([]any)
		if !ok {
			return errAmbiguousSettings
		}
		for _, arg := range value {
			if _, ok := arg.(string); !ok {
				return errAmbiguousSettings
			}
		}
		arrays[i] = value
	}
	if m.clear["args"] {
		next["args"] = []any{}
	} else if len(arrays[0]) > 0 && (omitted || len(arrays[1]) == 0) {
		if changed && !m.canRetarget {
			return credentialDestinationError()
		}
		m.retainedPrivate = true
		next["args"] = arrays[0]
	}
	return nil
}

func (m *monitorPrivateMerge) headers(next, old map[string]any, prefix string, omitted, changed bool) error {
	previous, _ := old["headers"].(map[string]any)
	submitted, _ := next["headers"].(map[string]any)
	if old["headers"] != nil && previous == nil || next["headers"] != nil && submitted == nil {
		return errAmbiguousSettings
	}
	oldByName := make(map[string]any, len(previous))
	for name, value := range previous {
		oldByName[strings.ToLower(name)] = value
	}
	for name := range submitted {
		path := strings.ToLower(prefix + "headers." + name)
		prior, err := settingString(oldByName, strings.ToLower(name))
		if err != nil {
			return err
		}
		value, err := settingString(submitted, name)
		if err != nil {
			return err
		}
		if m.clear[path] {
			submitted[name] = ""
		} else if prior != "" && (omitted || value == "") {
			if changed && !m.canRetarget {
				return credentialDestinationError()
			}
			m.retainedPrivate = true
			submitted[name] = prior
		}
	}
	return nil
}

func (m *monitorPrivateMerge) steps(next, old map[string]any, omitted, changed bool) error {
	previous, _ := old["steps"].([]any)
	submitted, _ := next["steps"].([]any)
	if old["steps"] != nil && previous == nil || next["steps"] != nil && submitted == nil {
		return errAmbiguousSettings
	}
	inPlace, err := sameStepOrder(submitted, previous)
	if err != nil {
		return err
	}
	for i, entry := range submitted {
		step, ok := entry.(map[string]any)
		if !ok {
			return errAmbiguousSettings
		}
		var match map[string]any
		var matches []map[string]any
		for j, entry := range previous {
			candidate, ok := entry.(map[string]any)
			if !ok {
				return errAmbiguousSettings
			}
			if inPlace && i != j {
				continue
			}
			same := i == j
			if !omitted {
				var err error
				if same, err = sameStep(step, candidate); err != nil {
					return err
				}
			}
			if same {
				match = candidate
				matches = append(matches, candidate)
			}
		}
		prefix := "steps." + strconv.Itoa(i) + "."
		if len(matches) > 1 {
			for _, candidate := range matches {
				retained, err := m.retainsStepFields(step, candidate, prefix)
				if err != nil {
					return err
				}
				if retained {
					return fmt.Errorf("step %d has an ambiguous saved identity; provide replacement private fields or clear them explicitly", i+1)
				}
			}
			match = nil
		}
		oldURL, err := settingString(match, "url")
		if err != nil {
			return err
		}
		newURL, err := settingString(step, "url")
		if err != nil {
			return err
		}
		if omitted && m.clear[prefix+"url"] {
			newURL = ""
		}
		resolved, retained := mergeURL(newURL, oldURL, URLOrigin(oldURL), m.clear[prefix+"url"])
		if omitted && oldURL != "" && oldURL != URLOrigin(oldURL) && !m.clear[prefix+"url"] {
			retained = true
		}
		if retained && changed && !m.canRetarget {
			return credentialDestinationError()
		}
		m.retainedPrivate = m.retainedPrivate || retained
		step["url"] = resolved
		stepChanged := changed || resolved != oldURL
		if err := m.stringField(step, match, "body", prefix+"body", omitted, stepChanged); err != nil {
			return err
		}
		for _, key := range []string{"extract_regex", "extract_json"} {
			if err := m.stringField(step, match, key, prefix+key, omitted, m.agentGained); err != nil {
				return err
			}
		}
		if err := m.headers(step, match, prefix, omitted, stepChanged); err != nil {
			return err
		}
	}
	return nil
}

// sameStepOrder reports whether every submitted step is the saved step in the
// same place, as far as the redacted copy can show.
func sameStepOrder(submitted, previous []any) (bool, error) {
	if len(submitted) != len(previous) {
		return false, nil
	}
	for i := range submitted {
		next, _ := submitted[i].(map[string]any)
		old, _ := previous[i].(map[string]any)
		if next == nil || old == nil {
			return false, errAmbiguousSettings
		}
		if same, err := sameStep(next, old); err != nil || !same {
			return false, err
		}
	}
	return true, nil
}

func sameStep(next, old map[string]any) (bool, error) {
	var text [4]string
	for i, field := range []struct {
		step map[string]any
		key  string
	}{{next, "name"}, {old, "name"}, {next, "url"}, {old, "url"}} {
		var err error
		if text[i], err = settingString(field.step, field.key); err != nil {
			return false, err
		}
	}
	return text[0] == text[1] && (text[2] == "" || text[2] == text[3] || text[2] == URLOrigin(text[3])), nil
}

func (m *monitorPrivateMerge) retainsStepFields(next, old map[string]any, prefix string) (bool, error) {
	for _, key := range []string{"url", "body", "extract_regex", "extract_json"} {
		previous, err := settingString(old, key)
		if err != nil {
			return false, err
		}
		submitted, err := settingString(next, key)
		if err != nil {
			return false, err
		}
		if m.clear[prefix+key] || previous == "" {
			continue
		}
		if key != "url" && submitted == "" || key == "url" && previous != submitted && (submitted == "" || submitted == URLOrigin(previous)) {
			return true, nil
		}
	}
	previous, _ := old["headers"].(map[string]any)
	submitted, _ := next["headers"].(map[string]any)
	oldByName := make(map[string]any, len(previous))
	for name, value := range previous {
		oldByName[strings.ToLower(name)] = value
	}
	for name := range submitted {
		if m.clear[strings.ToLower(prefix+"headers."+name)] {
			continue
		}
		value, err := settingString(submitted, name)
		if err != nil {
			return false, err
		}
		if value != "" {
			continue
		}
		stored, err := settingString(oldByName, strings.ToLower(name))
		if err != nil {
			return false, err
		}
		if stored != "" {
			return true, nil
		}
	}
	return false, nil
}

// A later step can transmit an earlier response, including credentials that
// were absent from the saved request itself. Retaining any private input keeps
// the complete chain fixed. Independent, unchanged requests may be reordered;
// extraction or interpolation makes order part of the authorization boundary.
func samePrivateStepFlow(next, old any) bool {
	previous, previousOK := old.([]any)
	submitted, submittedOK := next.([]any)
	if !previousOK || !submittedOK || len(previous) != len(submitted) {
		return reflect.DeepEqual(next, old)
	}
	previous = canonicalPrivateSteps(previous)
	submitted = canonicalPrivateSteps(submitted)
	ordered := true
	for i := range submitted {
		if !reflect.DeepEqual(submitted[i], previous[i]) {
			ordered = false
			break
		}
	}
	if ordered {
		return true
	}
	used := make([]bool, len(previous))
	for _, entry := range submitted {
		step, ok := entry.(map[string]any)
		if !ok || stepHasDataFlow(step) {
			return false
		}
		found := false
		for i, candidate := range previous {
			if !used[i] && reflect.DeepEqual(entry, candidate) {
				used[i], found = true, true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func canonicalPrivateSteps(steps []any) []any {
	// HTTP header spelling is case-insensitive. Normalize each bounded step
	// once; preserve every other field because it can change execution.
	result := make([]any, len(steps))
	for i, entry := range steps {
		step, ok := entry.(map[string]any)
		if !ok {
			result[i] = entry
			continue
		}
		copy := make(map[string]any, len(step))
		for key, value := range step {
			copy[key] = value
		}
		if headers, ok := step["headers"].(map[string]any); ok {
			normalized := make(map[string]any, len(headers))
			for name, value := range headers {
				normalized[strings.ToLower(name)] = value
			}
			copy["headers"] = normalized
		}
		result[i] = copy
	}
	return result
}

func stepHasDataFlow(step map[string]any) bool {
	for _, key := range []string{"extract_var", "extract_regex", "extract_json"} {
		if value := step[key]; value != nil && value != "" {
			return true
		}
	}
	for _, key := range []string{"url", "body"} {
		if value, _ := step[key].(string); strings.Contains(value, "{{") {
			return true
		}
	}
	if headers, ok := step["headers"].(map[string]any); ok {
		for name, value := range headers {
			text, _ := value.(string)
			if strings.Contains(name, "{{") || strings.Contains(text, "{{") {
				return true
			}
		}
	}
	return false
}

func sameID(a, b *int64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}
