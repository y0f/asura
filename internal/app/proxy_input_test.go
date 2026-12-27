package app

import (
	"testing"

	"github.com/y0f/asura/v4/internal/storage"
)

// \u00df and \u1e9e, and both forms of the small sigma, are equal without case but
// are different domain names.
func TestProxyPasswordStaysWithItsHost(t *testing.T) {
	for _, tc := range []struct {
		old, next string
		refused   bool
	}{
		{"stra\u00dfe.example", "stra\u1e9ee.example", true},
		{"\u03b2\u03cc\u03bb\u03bf\u03c2.example", "\u03b2\u03cc\u03bb\u03bf\u03c3.example", true},
		{"proxy.example", "PROXY.example", false},
		{"stra\u00dfe.example", "stra\u00dfe.example", false},
	} {
		current := &storage.Proxy{Name: "p", Protocol: "http", Host: tc.old, Port: 8080, AuthUser: "u", AuthPass: "private"}
		if _, err := (ProxyInput{Host: &tc.next}).apply(current, false); (err != nil) != tc.refused {
			t.Errorf("%s to %s: %v, want refused %v", tc.old, tc.next, err, tc.refused)
		}
	}
}
