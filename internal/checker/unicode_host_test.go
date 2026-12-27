package checker

import (
	"bufio"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/y0f/asura/v4/internal/model"
)

type targetRecorder struct{ kind, target string }

func (c *targetRecorder) Type() string { return c.kind }

func (c *targetRecorder) Check(_ context.Context, monitor *model.Monitor) (*Result, error) {
	c.target = monitor.Target
	return &Result{Status: "up"}, nil
}

func TestCheckersGetTheASCIIFormOfAHost(t *testing.T) {
	for _, tc := range []struct{ kind, target, want string }{
		{"tcp", "münchen.de:443", "xn--mnchen-3ya.de:443"},
		{"udp", "münchen.de:53", "xn--mnchen-3ya.de:53"},
		{"tls", "MÜNCHEN.de", "xn--mnchen-3ya.de"},
		{"icmp", "例え.jp", "xn--r8jz45g.jp"},
		{"dns", "_dmarc.münchen.de", "_dmarc.xn--mnchen-3ya.de"},
		{"dns", "münchen.de.", "xn--mnchen-3ya.de."},
		{"domain", " www.münchen.de ", "www.xn--mnchen-3ya.de"},
		{"grpc", "straße.de", "xn--strae-oqa.de"},
		{"mqtt", "münchen.de", "xn--mnchen-3ya.de"},
		{"smtp", "münchen.de", "xn--mnchen-3ya.de"},
		{"ssh", "münchen.de", "xn--mnchen-3ya.de"},
		{"redis", "münchen.de", "xn--mnchen-3ya.de"},
		{"postgresql", "münchen.de", "xn--mnchen-3ya.de"},
		{"tcp", "10.0.0.1／b.example:80", "10.0.0.1／b.example:80"},
		{"tcp", "My_Host.example:80", "My_Host.example:80"},
		{"tcp", "[2001:db8::1]:80", "[2001:db8::1]:80"},
		{"icmp", "2001:db8::1", "2001:db8::1"},
		{"http", "https://münchen.de/ä", "https://münchen.de/ä"}, // net/http converts it
		{"command", "/opt/prüfung", "/opt/prüfung"},
		{"docker", "prüfung", "prüfung"},
	} {
		recorder := &targetRecorder{kind: tc.kind}
		registry := NewRegistry()
		registry.Register(recorder)
		c, err := registry.Get(tc.kind)
		if err != nil {
			t.Fatal(err)
		}
		monitor := &model.Monitor{Type: tc.kind, Target: tc.target}
		if _, err := Run(t.Context(), c, monitor, slog.New(slog.DiscardHandler)); err != nil {
			t.Fatal(err)
		}
		if recorder.target != tc.want || monitor.Target != tc.target {
			t.Errorf("%s %q: checked %q, want %q; monitor now has %q", tc.kind, tc.target, recorder.target, tc.want, monitor.Target)
		}
	}
}

// The private-address check is only worth something if the proxy is asked for
// the very host that was checked. net/http itself converts a Unicode host in two
// ways, one of which keeps capitals apart.
func TestProxyIsAskedForTheHostThatWasChecked(t *testing.T) {
	var asked string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.Host
		if r.URL.Path == "/redirect" {
			w.Header().Set("Location", "http://B\u00dcCHER.example:81/")
			w.WriteHeader(http.StatusFound)
		}
	}))
	defer proxy.Close()

	for target, want := range map[string]string{
		"http://m\u00fcnchen.example/":    "xn--mnchen-3ya.example",
		"http://M\u00dcNCHEN.example:80/": "xn--mnchen-3ya.example:80",
		"http://\uff11\uff10.0.0.1/":      "10.0.0.1",
		"http://a.example/redirect":       "xn--bcher-kva.example:81",
		"http://EXAMPLE.test/unchanged":   "EXAMPLE.test",
	} {
		asked = ""
		monitor := &model.Monitor{Type: "http", Target: target, Timeout: 5, ProxyURL: proxy.URL}
		result, err := (&HTTPChecker{AllowPrivate: true}).Check(t.Context(), monitor)
		if err != nil || result.Status != "up" || asked != want {
			t.Errorf("%s: the proxy was asked for %q, want %q (%+v %v)", target, asked, want, result, err)
		}
	}
}

func TestProxiedUnicodeHostIsCheckedForPrivateAddresses(t *testing.T) {
	original := lookupProxyTarget
	t.Cleanup(func() { lookupProxyTarget = original })
	lookupProxyTarget = func(_ context.Context, _, host string) ([]net.IP, error) {
		switch host {
		case "xn--mnchen-3ya.example":
			return []net.IP{net.ParseIP("10.0.0.1")}, nil
		case "xn--bcher-kva.example":
			return []net.IP{net.ParseIP("93.184.216.34")}, nil
		}
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	for host, blocked := range map[string]bool{
		"b\u00fccher.example":                  false,
		"m\u00fcnchen.example":                 true,
		"M\u00dcNCHEN.example:8080":            true,
		"\uff11\uff10.0.0.1:80":                true, // full-width digits
		"\u00fc\u200d.example":                 true, // not a valid name, so not one that was checked
		"10.0.0.1\uff0f.b\u00fccher.example":   true, // becomes a slash, which would end the host
		"10.0.0.1\uff1a80.b\u00fccher.example": true,
		"10.0.0.1\uff20b\u00fccher.example":    true,
	} {
		if err := validateProxiedURL(t.Context(), &url.URL{Host: host}, false); (err != nil) != blocked {
			t.Errorf("target %q: %v, want blocked %v", host, err, blocked)
		}
		req := httptest.NewRequest("GET", "http://placeholder/", nil)
		req.URL.Host = host
		if err := proxiedRedirectPolicy(redirectPolicy(10), false)(req, nil); (err != nil) != blocked {
			t.Errorf("redirect to %q: %v, want blocked %v", host, err, blocked)
		}
		monitor := &model.Monitor{Target: (&url.URL{Scheme: "http", Host: host, Path: "/"}).String(), Timeout: 1, ProxyURL: "http://192.0.2.1:1"}
		for _, c := range []Checker{&HTTPChecker{}, &WebSocketChecker{}} {
			if !blocked {
				continue
			}
			monitor.Target = strings.Replace(monitor.Target, "http:", map[string]string{"http": "http:", "websocket": "ws:"}[c.Type()], 1)
			result, err := c.Check(t.Context(), monitor)
			if err != nil || !strings.Contains(result.Message, "blocked: proxied target") && !strings.Contains(result.Message, "invalid") {
				t.Errorf("%s %q: %+v %v, want it refused before the proxy", c.Type(), monitor.Target, result, err)
			}
		}
	}
}

func TestCustomHostCannotChangeAUnicodeProxiedTarget(t *testing.T) {
	for _, tc := range []struct {
		target, host string
		refused      bool
	}{
		{"http://xn--mnchen-3ya.example/", "xn--mnchen-3ya.example", false},
		{"http://xn--mnchen-3ya.example/", "M\u00dcNCHEN.example", true},
		{"http://k.example/", "\u212a.example", true}, // the Kelvin sign folds to k
		{"http://k.example/", "K.example", false},
	} {
		target, err := url.Parse(tc.target)
		if err != nil {
			t.Fatal(err)
		}
		if err := validateProxiedHost(target, tc.host); (err != nil) != tc.refused {
			t.Errorf("Host %q for %s: %v, want refused %v", tc.host, tc.target, err, tc.refused)
		}
	}
}

// DENIC answers "Status: invalid" to the ASCII form, registered or not, and
// EURid answers either form with the Unicode one.
func TestWhoisOfAUnicodeDomain(t *testing.T) {
	for _, tc := range []struct{ target, asked, reply, want string }{
		{"m\u00fcnchen.de", "m\u00fcnchen.de", "Domain: m\u00fcnchen.de\nDomain-Ace: xn--mnchen-3ya.de\nStatus: connect\n", "up"},
		{"xn--mnchen-3ya.de", "m\u00fcnchen.de", "Domain: m\u00fcnchen.de\nStatus: connect\n", "up"},
		{"m\u00fcnchen.de", "m\u00fcnchen.de", "Domain: m\u00fcnchen.de\nStatus: free\n", "down"},
		{"example.de", "example.de", "Domain: example.de\nStatus: connect\n", "up"},
		{"m\u00fcnchen.eu", "xn--mnchen-3ya.eu", "Domain: m\u00fcnchen.eu\n", "up"},
		{"m\u00fcnchen.eu", "xn--mnchen-3ya.eu", "Domain: b\u00fccher.eu\n", "degraded"},
	} {
		var asked string
		c := &DomainChecker{dial: func(_ context.Context, _, addr string) (net.Conn, error) {
			if !strings.HasSuffix(addr, ":43") {
				return nil, net.ErrClosed
			}
			client, server := net.Pipe()
			go func() {
				defer server.Close()
				line, _ := bufio.NewReader(server).ReadString('\n')
				asked = strings.TrimSpace(line)
				_, _ = io.WriteString(server, tc.reply)
			}()
			return client, nil
		}}
		registry := NewRegistry()
		registry.Register(c)
		checker, err := registry.Get("domain")
		if err != nil {
			t.Fatal(err)
		}
		result, err := checker.Check(t.Context(), &model.Monitor{Type: "domain", Target: tc.target, Timeout: 5})
		if err != nil || result.Status != tc.want || asked != tc.asked {
			t.Errorf("%s: asked for %q, want %q; %+v %v, want %s", tc.target, asked, tc.asked, result, err, tc.want)
		}
	}
}
