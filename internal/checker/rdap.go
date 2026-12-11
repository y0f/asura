package checker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	rdapBootstrapURL   = "https://data.iana.org/rdap/dns.json"
	rdapBootstrapTTL   = 24 * time.Hour
	rdapBootstrapRetry = time.Minute
	maxRDAPBody        = 1 << 20
	maxRDAPRedirects   = 5
)

// rdapBootstrap caches IANA's registry of RDAP servers (RFC 9224). When a
// refresh fails the previous copy stays in use.
type rdapBootstrap struct {
	mu        sync.Mutex
	servers   map[string]string // top-level domain to base URL
	refreshAt time.Time
	attempts  map[rdapRoute]*rdapAttempt
}

// rdapRoute is how a monitor reaches IANA. One whose proxy is down must not
// keep the list from the others.
type rdapRoute struct {
	proxyURL string
	timeout  int
}

// rdapAttempt is the last failed download over a route. Its mutex is held
// during a download, so monitors that share the route wait for one result.
type rdapAttempt struct {
	mu      sync.Mutex
	err     error
	retryAt time.Time
}

// server returns the base URL of the RDAP server responsible for domain.
func (b *rdapBootstrap) server(ctx context.Context, client *http.Client, route rdapRoute, domain string) (string, error) {
	servers, err := b.load(ctx, client, route)
	if err != nil {
		return "", err
	}
	for suffix := domain; ; {
		if server, ok := servers[suffix]; ok {
			return server, nil
		}
		_, parent, found := strings.Cut(suffix, ".")
		if !found {
			return "", errNoLookupService
		}
		suffix = parent
	}
}

func (b *rdapBootstrap) load(ctx context.Context, client *http.Client, route rdapRoute) (map[string]string, error) {
	servers, attempt := b.cached(route)
	if attempt == nil {
		return servers, nil
	}
	// A refresh must leave time for the query that follows it.
	if servers != nil {
		if !attempt.mu.TryLock() {
			return servers, nil
		}
		if deadline, ok := ctx.Deadline(); ok {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, time.Until(deadline)/2)
			defer cancel()
		}
	} else {
		attempt.mu.Lock()
	}
	defer attempt.mu.Unlock()
	if servers, stale := b.cached(route); stale == nil {
		return servers, nil
	}
	if !time.Now().Before(attempt.retryAt) {
		fetched, err := fetchRDAPServers(ctx, client)
		if err == nil {
			b.store(fetched)
			return fetched, nil
		}
		attempt.err = fmt.Errorf("load RDAP server list: %w", err)
		attempt.retryAt = time.Now().Add(rdapBootstrapRetry)
	}
	if servers != nil {
		return servers, nil
	}
	return nil, attempt.err
}

// cached returns the list, and the attempt to refresh it with once it is due.
func (b *rdapBootstrap) cached(route rdapRoute) (map[string]string, *rdapAttempt) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if time.Now().Before(b.refreshAt) {
		return b.servers, nil
	}
	if b.attempts == nil {
		b.attempts = make(map[rdapRoute]*rdapAttempt)
	}
	if b.attempts[route] == nil {
		b.attempts[route] = &rdapAttempt{}
	}
	return b.servers, b.attempts[route]
}

func (b *rdapBootstrap) store(servers map[string]string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.servers, b.refreshAt, b.attempts = servers, time.Now().Add(rdapBootstrapTTL), nil
}

func fetchRDAPServers(ctx context.Context, client *http.Client) (map[string]string, error) {
	status, body, err := rdapGet(ctx, client, rdapBootstrapURL)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("status %d", status)
	}
	// Each service pairs a list of top-level domains with a list of base URLs.
	var bootstrap struct {
		Services [][2][]string `json:"services"`
	}
	if err := json.Unmarshal(body, &bootstrap); err != nil {
		return nil, fmt.Errorf("decode: %w", err)
	}
	servers := make(map[string]string)
	for _, service := range bootstrap.Services {
		tlds, urls := service[0], service[1]
		for _, base := range urls {
			if !strings.HasPrefix(base, "https://") {
				continue
			}
			for _, tld := range tlds {
				servers[strings.ToLower(tld)] = strings.TrimSuffix(base, "/")
			}
			break
		}
	}
	if len(servers) == 0 {
		return nil, errors.New("it names no servers")
	}
	return servers, nil
}

// queryRDAP looks a domain up at its registry (RFC 9082, RFC 9083).
func queryRDAP(ctx context.Context, client *http.Client, bootstrap *rdapBootstrap, route rdapRoute, domain string) (domainRecord, error) {
	server, err := bootstrap.server(ctx, client, route, domain)
	if err != nil {
		return domainRecord{}, err
	}
	status, body, err := rdapGet(ctx, client, server+"/domain/"+url.PathEscape(domain))
	if err != nil {
		return domainRecord{}, fmt.Errorf("RDAP query failed: %w", err)
	}
	switch status {
	case http.StatusOK:
		return parseRDAP(body)
	case http.StatusNotFound:
		return domainRecord{}, errDomainNotFound
	default:
		return domainRecord{}, fmt.Errorf("%w: the RDAP server answered with status %d", errInconclusive, status)
	}
}

func parseRDAP(body []byte) (domainRecord, error) {
	var response struct {
		ObjectClassName string `json:"objectClassName"`
		Events          []struct {
			Action string `json:"eventAction"`
			Date   string `json:"eventDate"`
		} `json:"events"`
	}
	if err := json.Unmarshal(body, &response); err != nil || response.ObjectClassName != "domain" {
		return domainRecord{}, fmt.Errorf("%w: the RDAP server sent no domain record", errInconclusive)
	}
	record := domainRecord{body: string(body)}
	for _, event := range response.Events {
		if event.Action != "expiration" {
			continue
		}
		if expiry, ok := parseDate(event.Date); ok {
			record.expiry = expiry
		}
	}
	return record, nil
}

func rdapGet(ctx context.Context, client *http.Client, target string) (status int, body []byte, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return 0, nil, requestError(err)
	}
	req.Header.Set("Accept", "application/rdap+json, application/json")
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, requestError(err)
	}
	defer resp.Body.Close()
	body, err = io.ReadAll(io.LimitReader(resp.Body, maxRDAPBody))
	return resp.StatusCode, body, err
}
