package assertion

import (
	"errors"
	"io"
	"regexp"
	"regexp/syntax"
	"sync"
	"time"
	"unicode/utf8"
)

const regexCacheCapacity = 256
const maxCachedPatternBytes = 4096

const (
	// maxPatternSize limits what a pattern, or all those of a condition set, can
	// expand to. A few repetitions make a short one large.
	maxPatternSize = 100_000
	// maxCachedPatternSize bounds the memory that the cache can hold.
	maxCachedPatternSize = 5000
	// maxDirectWork is the pattern size times the text length that is matched
	// without looking at the clock. It takes well under a second.
	maxDirectWork int64 = 200_000_000
)

var errPatternSize = errors.New("the regular expression is too large")

// Pattern is a regular expression that stops at a deadline. Matching takes time
// proportional to the size of the pattern times that of the text, and both can
// be large.
type Pattern struct {
	re   *regexp.Regexp
	size int
}

// CompilePattern refuses patterns that are too large.
func CompilePattern(pattern string) (*Pattern, error) {
	parsed, err := syntax.Parse(pattern, syntax.Perl)
	if err != nil {
		return nil, err
	}
	size := expandedSize(parsed)
	if size > maxPatternSize {
		return nil, errPatternSize
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, err
	}
	return &Pattern{re: re, size: size}, nil
}

func expandedSize(re *syntax.Regexp) int {
	size := 1
	if re.Op == syntax.OpLiteral {
		size = len(re.Rune)
	}
	for _, sub := range re.Sub {
		size += expandedSize(sub)
	}
	if re.Op == syntax.OpRepeat {
		size *= max(re.Min, re.Max, 1)
	}
	return size
}

// match reports whether text matches. After the deadline the answer is not
// reliable.
func (p *Pattern) match(text string, deadline time.Time) bool {
	if p.direct(text) {
		return p.re.MatchString(text)
	}
	return p.re.MatchReader(&timedText{text: text, deadline: deadline})
}

// Submatch returns the first match and its groups, or nil without one before
// the deadline.
func (p *Pattern) Submatch(text string, deadline time.Time) []string {
	if p.direct(text) {
		return p.re.FindStringSubmatch(text)
	}
	reader := &timedText{text: text, deadline: deadline}
	at := p.re.FindReaderSubmatchIndex(reader)
	if at == nil || reader.expired {
		return nil
	}
	groups := make([]string, len(at)/2)
	for i := range groups {
		if at[2*i] >= 0 {
			groups[i] = text[at[2*i]:at[2*i+1]]
		}
	}
	return groups
}

func (p *Pattern) direct(text string) bool {
	return int64(p.size)*int64(len(text)) <= maxDirectWork
}

// timedText ends at the deadline, and matching with it.
type timedText struct {
	text     string
	deadline time.Time
	at, read int
	expired  bool
}

func (t *timedText) ReadRune() (rune, int, error) {
	if t.read%64 == 0 && time.Now().After(t.deadline) {
		t.expired = true
	}
	if t.expired || t.at == len(t.text) {
		return 0, 0, io.EOF
	}
	r, size := utf8.DecodeRuneInString(t.text[t.at:])
	t.at += size
	t.read++
	return r, size, nil
}

// A bounded insertion-order cache avoids retaining every historical monitor
// pattern for the server's lifetime. Oversized patterns remain supported but
// are not retained. Compilation happens outside the lock.
type regexCache struct {
	mu      sync.RWMutex
	entries map[string]*Pattern
	order   [regexCacheCapacity]string
	next    int
}

var compiledPatterns regexCache

func compileRegex(pattern string) (*Pattern, error) {
	return compiledPatterns.compile(pattern)
}

func (c *regexCache) compile(pattern string) (*Pattern, error) {
	c.mu.RLock()
	compiled := c.entries[pattern]
	c.mu.RUnlock()
	if compiled != nil {
		return compiled, nil
	}
	compiled, err := CompilePattern(pattern)
	if err != nil || len(pattern) > maxCachedPatternBytes || compiled.size > maxCachedPatternSize {
		return compiled, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if existing := c.entries[pattern]; existing != nil {
		return existing, nil
	}
	if c.entries == nil {
		c.entries = make(map[string]*Pattern, regexCacheCapacity)
	}
	if len(c.entries) == regexCacheCapacity {
		delete(c.entries, c.order[c.next])
	}
	c.entries[pattern] = compiled
	c.order[c.next] = pattern
	c.next = (c.next + 1) % regexCacheCapacity
	return compiled, nil
}
