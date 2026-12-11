package checker

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/y0f/asura/v4/internal/model"
)

// registryFixture plays IANA, an RDAP server and a WHOIS server.
type registryFixture struct {
	rdapStatus int
	rdapBody   string
	whois      string // "" accepts the connection and closes it
	noWhois    bool   // refuses connections
	bootstraps atomic.Int64
}

func (f *registryFixture) checker(t *testing.T) *DomainChecker {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Host == "data.iana.org":
			f.bootstraps.Add(1)
			io.WriteString(w, `{"services":[[["net","com"],["http://plain.test/","https://rdap.test/v1/"]]]}`)
		case r.Host == "rdap.test" && r.URL.Path == "/v1/domain/example.com":
			w.WriteHeader(f.rdapStatus)
			io.WriteString(w, f.rdapBody)
		default:
			t.Errorf("unexpected request to %s%s", r.Host, r.URL.Path)
		}
	}))
	t.Cleanup(srv.Close)
	whois, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { whois.Close() })
	go func() {
		for {
			conn, err := whois.Accept()
			if err != nil {
				return
			}
			conn.Read(make([]byte, 512))
			io.WriteString(conn, f.whois)
			conn.Close()
		}
	}()
	return &DomainChecker{
		tlsConfig: &tls.Config{InsecureSkipVerify: true},
		dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			target := srv.Listener.Addr().String()
			if strings.HasSuffix(addr, ":43") {
				if f.noWhois {
					return nil, net.ErrClosed
				}
				target = whois.Addr().String()
			}
			return (&net.Dialer{}).DialContext(ctx, network, target)
		},
	}
}

func TestDomainLookup(t *testing.T) {
	far := time.Now().AddDate(1, 0, 0).UTC().Format(time.RFC3339)
	past := time.Now().AddDate(0, 0, -1).UTC().Format(time.RFC3339)
	rdap := func(expiry string) string {
		return `{"objectClassName":"domain","events":[{"eventAction":"registration","eventDate":"1995-08-14T04:00:00Z"},{"eventAction":"expiration","eventDate":"` + expiry + `"}]}`
	}
	const rdapNoExpiry = `{"objectClassName":"domain","events":[]}`
	for _, tc := range []struct {
		name            string
		fixture         *registryFixture
		status, message string
	}{
		{"RDAP expiry", &registryFixture{rdapStatus: 200, rdapBody: rdap(far), noWhois: true}, "up", "domain expires in"},
		{"RDAP expired", &registryFixture{rdapStatus: 200, rdapBody: rdap(past), whois: "Expiry Date: " + far}, "down", "domain expired on"},
		{"RDAP not found", &registryFixture{rdapStatus: 404, whois: "Expiry Date: " + far}, "down", "not registered"},
		{"RDAP without expiry, WHOIS with", &registryFixture{rdapStatus: 200, rdapBody: rdapNoExpiry, whois: "Expiry Date: " + past}, "down", "domain expired on"},
		{"no expiry published", &registryFixture{rdapStatus: 200, rdapBody: rdapNoExpiry, noWhois: true}, "up", "does not publish an expiry"},
		{"RDAP limited, WHOIS answers", &registryFixture{rdapStatus: 429, whois: "Expiry Date: " + far}, "up", "domain expires in"},
		{"RDAP limited, WHOIS not found", &registryFixture{rdapStatus: 429, whois: `No match for "EXAMPLE.COM".`}, "down", "not registered"},
		{"RDAP limited, WHOIS free", &registryFixture{rdapStatus: 429, whois: "example.com is free"}, "down", "not registered"},
		{"both limited", &registryFixture{rdapStatus: 429, whois: "Quota exceeded"}, "degraded", "could not be determined"},
		{"RDAP limited, WHOIS unreachable", &registryFixture{rdapStatus: 429, noWhois: true}, "degraded", "status 429"},
		{"RDAP serves something else", &registryFixture{rdapStatus: 200, rdapBody: "<html>", noWhois: true}, "degraded", "no domain record"},
		{"WHOIS without expiry", &registryFixture{rdapStatus: 503, whois: "Domain: example.com\nStatus: connect\n"}, "up", "does not publish an expiry"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := tc.fixture.checker(t)
			got, err := c.Check(context.Background(), &model.Monitor{Target: "example.com", Timeout: 5})
			if err != nil || got.Status != tc.status || !strings.Contains(got.Message, tc.message) {
				t.Fatalf("result=%+v err=%v, want %s with %q", got, err, tc.status, tc.message)
			}
		})
	}
}

func TestDomainLookupWithoutService(t *testing.T) {
	c := (&registryFixture{}).checker(t)
	got, err := c.Check(context.Background(), &model.Monitor{Target: "example.unsupported", Timeout: 5})
	if err != nil || got.Status != "degraded" || !strings.Contains(got.Message, "no RDAP or WHOIS server") {
		t.Fatalf("result=%+v err=%v", got, err)
	}
}

func TestDomainRDAPServerListIsCached(t *testing.T) {
	f := &registryFixture{rdapStatus: 404}
	c := f.checker(t)
	check := func() *Result {
		got, err := c.Check(context.Background(), &model.Monitor{Target: "example.com", Timeout: 5})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	check()
	check()
	if n := f.bootstraps.Load(); n != 1 {
		t.Fatalf("server list fetched %d times for two checks", n)
	}
	c.bootstrap.refreshAt = time.Now().Add(-time.Second)
	check()
	if n := f.bootstraps.Load(); n != 2 {
		t.Fatalf("stale server list not refreshed: %d fetches", n)
	}
}

func TestMonitorDialerGuardsPrivateAddresses(t *testing.T) {
	for _, proxy := range []string{"", "socks5://127.0.0.1:1"} {
		c := &DomainChecker{}
		client := &http.Client{Transport: &http.Transport{DialContext: monitorDialer(&model.Monitor{Timeout: 1, ProxyURL: proxy}, c.AllowPrivate)}}
		if _, _, err := rdapGet(context.Background(), client, "https://127.0.0.1:9/domain/example.com"); err == nil || !strings.Contains(err.Error(), "private") {
			t.Errorf("proxy %q: private RDAP server error = %v", proxy, err)
		}
	}
}

func TestDomainRDAPServerListFailureStaysWithItsRoute(t *testing.T) {
	f := &registryFixture{rdapStatus: 404}
	c := f.checker(t)
	dial := c.dial
	var broken atomic.Bool
	var attempts atomic.Int64
	broken.Store(true)
	c.dial = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if strings.HasSuffix(addr, ":443") && broken.Load() {
			attempts.Add(1)
			return nil, net.ErrClosed
		}
		return dial(ctx, network, addr)
	}
	check := func(proxy string) string {
		got, err := c.Check(context.Background(), &model.Monitor{Target: "example.com", Timeout: 5, ProxyURL: proxy})
		if err != nil {
			t.Error(err)
			return ""
		}
		return got.Message
	}
	var monitors sync.WaitGroup
	for range 20 {
		monitors.Go(func() { check("socks5://down.test:1080") })
	}
	monitors.Wait()
	if n := attempts.Load(); n != 1 {
		t.Fatalf("20 monitors behind one proxy asked for the server list %d times", n)
	}
	broken.Store(false)
	for _, proxy := range []string{"", "socks5://down.test:1080"} {
		if got := check(proxy); !strings.Contains(got, "not registered") {
			t.Errorf("proxy %q: %s", proxy, got)
		}
	}
	if n := f.bootstraps.Load(); n != 1 {
		t.Fatalf("server list fetched %d times", n)
	}
}

func TestDomainCheckSurvivesAHangingRefresh(t *testing.T) {
	far := time.Now().AddDate(1, 0, 0).UTC().Format(time.RFC3339)
	f := &registryFixture{rdapStatus: 200, rdapBody: `{"objectClassName":"domain","events":[{"eventAction":"expiration","eventDate":"` + far + `"}]}`, noWhois: true}
	c := f.checker(t)
	monitor := &model.Monitor{Target: "example.com", Timeout: 2}
	for _, hang := range []bool{false, true} {
		if hang {
			dial := c.dial
			c.dial = func(ctx context.Context, network, addr string) (net.Conn, error) {
				if strings.HasPrefix(addr, "data.iana.org") {
					<-ctx.Done()
					return nil, ctx.Err()
				}
				return dial(ctx, network, addr)
			}
			c.bootstrap.refreshAt = time.Now().Add(-time.Second)
		}
		if got, err := c.Check(context.Background(), monitor); err != nil || got.Status != "up" {
			t.Fatalf("hanging refresh %v: result=%+v err=%v", hang, got, err)
		}
	}
}
