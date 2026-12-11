package storage

import (
	"slices"
	"strings"
	"unicode/utf8"
)

// CleanText makes externally supplied text storable. PostgreSQL rejects NUL
// and invalid UTF-8, so one malformed response would otherwise lose the check
// that recorded it. Both dialects store the same cleaned value.
func CleanText(text string) string {
	if utf8.ValidString(text) && strings.IndexByte(text, 0) < 0 {
		return text
	}
	return strings.ReplaceAll(strings.ToValidUTF8(text, "\uFFFD"), "\x00", "")
}

func cleanArgs(args []any) []any {
	cloned := false
	for i, arg := range args {
		text, ok := arg.(string)
		if !ok {
			continue
		}
		clean := CleanText(text)
		if clean == text {
			continue
		}
		if !cloned {
			args, cloned = slices.Clone(args), true
		}
		args[i] = clean
	}
	return args
}
