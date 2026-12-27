package checker

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/y0f/asura/v4/internal/model"
	"golang.org/x/net/publicsuffix"
)

var (
	errDomainNotFound  = errors.New("domain is not registered")
	errNoLookupService = errors.New("no RDAP or WHOIS server is known for this top-level domain")
	errInconclusive    = errors.New("expiry could not be determined")
)

type DomainChecker struct {
	AllowPrivate bool

	bootstrap rdapBootstrap
	dial      dialFunc    // replaces the monitor's dialer in tests
	tlsConfig *tls.Config // replaces the default in tests
}

// domainRecord is what a registry says about a registered domain. The expiry
// is zero when the registry does not publish one.
type domainRecord struct {
	expiry time.Time
	body   string
}

func (c *DomainChecker) Type() string { return "domain" }

func (c *DomainChecker) Check(ctx context.Context, monitor *model.Monitor) (*Result, error) {
	settings, err := decodeSettings[model.DomainSettings](monitor)
	if err != nil {
		return invalidSettings(err), nil
	}

	warnDays := settings.WarnDaysBefore
	if warnDays <= 0 {
		warnDays = 30
	}

	domain := sanitizeDomain(monitor.Target)
	if domain == "" {
		return &Result{Status: "down", Message: "domain target is empty"}, nil
	}

	start := time.Now()
	record, err := c.lookup(ctx, monitor, domain)
	result := domainResult(record, err, warnDays)
	result.ResponseTime = time.Since(start).Milliseconds()
	result.Body = record.body
	return result, nil
}

// lookup asks the registry over RDAP and falls back to WHOIS when that gives
// no expiry date.
func (c *DomainChecker) lookup(ctx context.Context, monitor *model.Monitor, domain string) (domainRecord, error) {
	dial := c.dial
	if dial == nil {
		dial = monitorDialer(monitor, c.AllowPrivate)
	}
	timeout := time.Duration(monitor.Timeout) * time.Second
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	client := &http.Client{
		Transport:     &http.Transport{DialContext: dial, TLSClientConfig: c.tlsConfig, DisableKeepAlives: true, MaxResponseHeaderBytes: maxResponseHeaderBytes},
		CheckRedirect: redirectPolicy(maxRDAPRedirects),
	}
	rdapCtx, cancelRDAP := context.WithTimeout(ctx, timeout/2) // leave time for WHOIS
	rdap, rdapErr := queryRDAP(rdapCtx, client, &c.bootstrap, rdapRoute{monitor.ProxyURL, monitor.Timeout}, domain)
	cancelRDAP()
	if rdapErr == nil && !rdap.expiry.IsZero() || errors.Is(rdapErr, errDomainNotFound) {
		return rdap, rdapErr
	}

	whois, whoisErr := lookupWhois(ctx, domain, timeout, dial)
	switch {
	case whoisErr == nil && !whois.expiry.IsZero():
		return whois, nil
	case rdapErr == nil:
		return rdap, nil
	case whoisErr == nil || errors.Is(whoisErr, errDomainNotFound):
		return whois, whoisErr
	case errors.Is(rdapErr, errInconclusive), errors.Is(whoisErr, errNoLookupService):
		return rdap, rdapErr
	default:
		return whois, whoisErr
	}
}

// domainResult maps a lookup to a status. Only an expired or unregistered
// domain and a failed connection are down: a registry that keeps the expiry
// private or turns the query away says nothing bad about the domain.
func domainResult(record domainRecord, err error, warnDays int) *Result {
	switch {
	case errors.Is(err, errInconclusive), errors.Is(err, errNoLookupService):
		return &Result{Status: "degraded", Message: err.Error()}
	case err != nil:
		return &Result{Status: "down", Message: err.Error()}
	case record.expiry.IsZero():
		return &Result{Status: "up", Message: "domain is registered; its registry does not publish an expiry date"}
	}

	date := record.expiry.Format("2006-01-02")
	status, days := expiryStatus(record.expiry, time.Now(), warnDays)
	result := &Result{Status: status}
	switch status {
	case "down":
		result.Message = fmt.Sprintf("domain expired on %s", date)
	case "degraded":
		result.Message = fmt.Sprintf("domain expires in %d days (warning threshold: %d)", days, warnDays)
	default:
		result.Message = fmt.Sprintf("domain expires in %d days (%s)", days, date)
	}
	return result
}

func sanitizeDomain(target string) string {
	domain := strings.TrimSpace(target)
	if domain == "" {
		return ""
	}
	domain = strings.ToLower(domain)
	domain = strings.NewReplacer("\r", "", "\n", "").Replace(domain)

	domain = strings.TrimSuffix(domain, ".")

	// Reduce to the registrable domain (eTLD+1) so multi-label public
	// suffixes such as co.uk or com.au keep their registrant label.
	if reg, err := publicsuffix.EffectiveTLDPlusOne(domain); err == nil {
		return reg
	}
	return domain
}

func lookupWhois(ctx context.Context, domain string, timeout time.Duration, dial dialFunc) (domainRecord, error) {
	server := _whoisServers[extractTLD(domain)]
	if server == "" {
		return domainRecord{}, errNoLookupService
	}
	query := domain
	if strings.HasSuffix(domain, ".de") {
		// DENIC calls the ASCII form of a Unicode name invalid.
		if name, err := hostProfile.ToUnicode(domain); err == nil {
			query = name
		}
	}
	body, err := queryWhois(ctx, query, server, timeout, dial)
	if err != nil {
		return domainRecord{}, err
	}
	return parseWhois(domain, body)
}

func queryWhois(ctx context.Context, domain, server string, timeout time.Duration, dialFn dialFunc) (string, error) {
	conn, err := dialFn(ctx, "tcp", server+":43")
	if err != nil {
		return "", fmt.Errorf("WHOIS connection failed: %w", err)
	}
	defer closeConnOnCancel(ctx, conn)()

	conn.SetDeadline(time.Now().Add(timeout))

	if _, err = fmt.Fprintf(conn, "%s\r\n", domain); err != nil {
		return "", fmt.Errorf("WHOIS query failed: %w", err)
	}

	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 0, 4096), 4096)
	var response strings.Builder
	for scanner.Scan() {
		response.WriteString(scanner.Text())
		response.WriteByte('\n')
		if response.Len() > 8192 {
			break
		}
	}

	body := response.String()
	if body == "" && scanner.Err() != nil {
		return "", fmt.Errorf("WHOIS read failed: %w", scanner.Err())
	}
	return body, nil
}

var _whoisNotFound = []string{
	"no match", "not found", "no data found", "no entries found", "no object found",
	"status: free", "status: available",
}

// parseWhois interprets a WHOIS response, which has no standard format. A
// response without a recognizable record is inconclusive: it usually means
// that the server limits the query rate.
func parseWhois(domain, body string) (domainRecord, error) {
	record := domainRecord{body: body}
	if expiry, err := parseWhoisExpiry(body); err == nil {
		record.expiry = expiry
		return record, nil
	}
	lower := strings.ToLower(body)
	notFound := slices.ContainsFunc(_whoisNotFound, func(phrase string) bool { return strings.Contains(lower, phrase) })
	if notFound || strings.Contains(lower, domain+" is free") {
		return record, errDomainNotFound
	}
	if !slices.ContainsFunc(strings.Split(lower, "\n"), func(line string) bool {
		key, value, _ := strings.Cut(line, ":")
		key = strings.TrimSpace(key)
		return (key == "domain" || key == "domain name") && asciiHost(strings.TrimSpace(value)) == domain
	}) {
		return record, fmt.Errorf("%w: the WHOIS server returned no registration data and may be limiting queries", errInconclusive)
	}
	return record, nil
}

func extractTLD(domain string) string {
	parts := strings.Split(domain, ".")
	if len(parts) < 2 {
		return domain
	}
	return "." + parts[len(parts)-1]
}

var _whoisServers = map[string]string{
	".com":   "whois.verisign-grs.com",
	".net":   "whois.verisign-grs.com",
	".org":   "whois.pir.org",
	".info":  "whois.afilias.net",
	".io":    "whois.nic.io",
	".dev":   "whois.nic.google",
	".app":   "whois.nic.google",
	".page":  "whois.nic.google",
	".me":    "whois.nic.me",
	".co":    "whois.nic.co",
	".us":    "whois.nic.us",
	".uk":    "whois.nic.uk",
	".de":    "whois.denic.de",
	".fr":    "whois.nic.fr",
	".nl":    "whois.sidn.nl",
	".eu":    "whois.eu",
	".ru":    "whois.tcinet.ru",
	".au":    "whois.auda.org.au",
	".ca":    "whois.cira.ca",
	".in":    "whois.registry.in",
	".br":    "whois.registro.br",
	".xyz":   "whois.nic.xyz",
	".biz":   "whois.nic.biz",
	".tech":  "whois.nic.tech",
	".cloud": "whois.nic.cloud",
	".site":  "whois.nic.site",
	".top":   "whois.nic.top",
	".name":  "whois.nic.name",
	".cc":    "ccwhois.verisign-grs.com",
	".tv":    "tvwhois.verisign-grs.com",
}

var _expiryPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)Registry Expiry Date:\s*(.+)`),
	regexp.MustCompile(`(?i)Registrar Registration Expiration Date:\s*(.+)`),
	regexp.MustCompile(`(?i)Expir(?:y|ation) Date:\s*(.+)`),
	regexp.MustCompile(`(?i)paid-till:\s*(.+)`),
	regexp.MustCompile(`(?i)expires:\s*(.+)`),
	regexp.MustCompile(`(?i)Expiration Time:\s*(.+)`),
	regexp.MustCompile(`(?i)expire:\s*(.+)`),
	regexp.MustCompile(`(?i)Valid Until:\s*(.+)`),
}

var _dateFormats = []string{
	time.RFC3339,
	"2006-01-02 15:04:05",
	"2006-01-02",
	"02-Jan-2006",
	"02/01/2006",
	"2006.01.02",
	"2006.01.02 15:04:05",
	"January 02 2006",
	"20060102",
}

func parseWhoisExpiry(response string) (time.Time, error) {
	for _, re := range _expiryPatterns {
		match := re.FindStringSubmatch(response)
		if len(match) < 2 {
			continue
		}
		if t, ok := parseDate(strings.TrimSpace(match[1])); ok {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("no expiry date found in WHOIS response")
}

func parseDate(value string) (time.Time, bool) {
	for _, format := range _dateFormats {
		if t, err := time.Parse(format, value); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}
