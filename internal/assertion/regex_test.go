package assertion

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestRegexCacheBoundsHistoricalPatternsAndPreservesResults(t *testing.T) {
	var cache regexCache
	for i := range regexCacheCapacity * 3 {
		value := fmt.Sprintf("monitor-%d", i)
		compiled, err := cache.compile("^" + value + "$")
		if err != nil || !compiled.re.MatchString(value) || compiled.re.MatchString(value+"extra") {
			t.Fatalf("wrong compiled pattern after edits: %v", err)
		}
	}
	if len(cache.entries) != regexCacheCapacity {
		t.Fatalf("historical patterns exceeded retention bound: %d", len(cache.entries))
	}
	old, err := cache.compile("^monitor-0$")
	if err != nil || !old.re.MatchString("monitor-0") || len(cache.entries) != regexCacheCapacity {
		t.Fatal("an evicted pattern could not be used again")
	}
	large := strings.Repeat("a", maxCachedPatternBytes+1)
	compiled, err := cache.compile(large)
	if err != nil || !compiled.re.MatchString(large) || cache.entries[large] != nil {
		t.Fatal("oversized pattern was rejected or retained")
	}
}

func TestRegexCacheConcurrentEditsAndReads(t *testing.T) {
	var cache regexCache
	var workers sync.WaitGroup
	for worker := range 4 {
		workers.Go(func() {
			for i := range regexCacheCapacity {
				pattern := fmt.Sprintf("^worker-%d-%d$", worker, i)
				if _, err := cache.compile(pattern); err != nil {
					t.Error(err)
				}
				compiled, err := cache.compile("^shared$")
				if err != nil || !compiled.re.MatchString("shared") {
					t.Error("concurrent compilation returned another pattern")
				}
			}
		})
	}
	workers.Wait()
	if len(cache.entries) > regexCacheCapacity {
		t.Fatal("concurrent insertion exceeded the cache bound")
	}
}

func TestPatternSize(t *testing.T) {
	many := strings.Repeat("(?:a?){1000}", 20)
	for pattern, want := range map[string]error{
		`(?i)version:\s*"?(\d+\.\d+)[\s\S]{0,1000}</html>`: nil,
		many:               nil,
		many + many + many: errPatternSize,
	} {
		if _, err := CompilePattern(pattern); err != want {
			t.Errorf("%.40s (%d bytes): %v, want %v", pattern, len(pattern), err, want)
		}
	}
	condition := `{"type":"body_regex","value":"` + many + `"}`
	for count, ok := range map[int]bool{1: true, 3: false} {
		conditions := strings.TrimSuffix(strings.Repeat(condition+",", count), ",")
		if _, err := Parse([]byte(`{"groups":[{"conditions":[` + conditions + `]}]}`)); (err == nil) != ok {
			t.Errorf("%d large patterns: %v", count, err)
		}
	}
}

func TestLargePatternStopsAtTheDeadline(t *testing.T) {
	text := strings.Repeat("é\xff a", 20_000) + "id=42;"
	slow := `(?s)(?:.?){1000}(?:.?){1000}id=(\d+)(x)?;`
	pattern, err := CompilePattern(slow)
	if err != nil || pattern.direct(text) {
		t.Fatalf("the pattern is not slow enough for this test: %v", err)
	}
	text = text[len(text)-3000:]
	pattern.size = int(maxDirectWork) // Reads text with the clock, but is quick.
	want := regexp.MustCompile(slow).FindStringSubmatch(text)
	later := time.Now().Add(time.Hour)
	if got := pattern.Submatch(text, later); !slices.Equal(got, want) || !pattern.match(text, later) {
		t.Errorf("before the deadline: %q, want %q", got, want)
	}
	past := time.Now().Add(-time.Second)
	if got := pattern.Submatch(text, past); got != nil || pattern.match(text, past) {
		t.Errorf("after the deadline: %q", got)
	}
	group := ConditionGroup{Conditions: []Assertion{{Type: "status_code", Value: "200"}}}
	if got := evalGroup(group, past, 500, "", nil, 0, nil, nil); len(got.Details) != 0 {
		t.Errorf("evaluated %d conditions after the deadline", len(got.Details))
	}
}
