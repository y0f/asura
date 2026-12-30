package checker

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/y0f/asura/v4/internal/assertion"
	"github.com/y0f/asura/v4/internal/model"
)

const (
	maxBodyRead            = 1 << 20 // 1MB
	maxResponseHeaderBytes = 64 << 10
)

var oauth2TokenCache oauthTokenCache

type oauth2CachedToken struct {
	mu            sync.Mutex
	token         string
	expiresAt     time.Time
	configuration [32]byte
}

type HTTPChecker struct {
	AllowPrivate bool
}

func (c *HTTPChecker) Type() string { return "http" }

func (c *HTTPChecker) Check(ctx context.Context, monitor *model.Monitor) (*Result, error) {
	settings, err := decodeSettings[model.HTTPSettings](monitor)
	if err != nil {
		return invalidSettings(err), nil
	}

	method := settings.Method
	if method == "" {
		method = "GET"
	}

	target := monitor.Target
	if settings.CacheBuster {
		target = cacheBustURL(target)
	}

	var bodyReader io.Reader
	if settings.Body != "" {
		bodyReader = strings.NewReader(settings.Body)
	}

	req, err := http.NewRequestWithContext(ctx, method, target, bodyReader)
	if err != nil {
		return &Result{Status: "down", Message: fmt.Sprintf("invalid request: %v", requestError(err))}, nil
	}

	applyBodyAndHeaders(req, settings)

	if settings.AuthMethod == "oauth2" {
		token, err := fetchOAuth2Token(ctx, monitor, settings, c.AllowPrivate)
		if err != nil {
			return &Result{Status: "down", Message: fmt.Sprintf("oauth2 token fetch failed: %v", err)}, nil
		}
		req.Header.Set("Authorization", "Bearer "+token)
	} else {
		applyAuthentication(req, settings)
	}

	timeout := time.Duration(monitor.Timeout) * time.Second
	baseDial := directDialer(timeout, c.AllowPrivate)

	tlsCfg := &tls.Config{InsecureSkipVerify: settings.SkipTLSVerify}
	if err := applyCertificates(tlsCfg, settings); err != nil {
		return &Result{Status: "down", Message: fmt.Sprintf("invalid TLS settings: %v", err)}, nil
	}

	transport := &http.Transport{
		DialContext:            baseDial,
		TLSClientConfig:        tlsCfg,
		DisableKeepAlives:      true,
		MaxResponseHeaderBytes: maxResponseHeaderBytes,
	}
	applyHTTPProxy(transport, monitor.ProxyURL, baseDial, c.AllowPrivate)

	checkRedirect := redirectPolicy(resolveMaxRedirects(settings))
	if HTTPProxyURL(monitor.ProxyURL) != nil {
		req.Host = asciiHost(req.Host)
		if err := validateProxiedURL(ctx, req.URL, c.AllowPrivate); err != nil {
			return &Result{Status: "down", Message: err.Error()}, nil
		}
		if err := validateProxiedHost(req.URL, req.Host); err != nil {
			return &Result{Status: "down", Message: err.Error()}, nil
		}
		// The proxy makes the final connection, so the safenet dial control
		// never sees redirect targets: validate each hop before following it.
		checkRedirect = proxiedRedirectPolicy(checkRedirect, c.AllowPrivate)
	}

	client := &http.Client{
		Transport:     transport,
		Timeout:       timeout,
		CheckRedirect: checkRedirect,
	}

	start := time.Now()
	resp, err := client.Do(req)
	elapsed := time.Since(start).Milliseconds()

	if err != nil {
		return &Result{
			Status:       "down",
			ResponseTime: elapsed,
			Message:      fmt.Sprintf("request failed: %v", requestError(err)),
		}, nil
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized && settings.AuthMethod == "oauth2" {
		// The token may have been revoked before its announced expiry.
		ClearOAuth2TokenCache(monitor.ID)
	}

	if strings.EqualFold(resp.Request.Method, http.MethodTrace) || strings.EqualFold(resp.Request.Method, "TRACK") {
		// Servers answer these with the request, including its credentials.
		resp.Body = http.NoBody
	}
	return buildHTTPResult(resp, elapsed, statusFailure(monitor, resp.StatusCode, settings.ExpectedStatus))
}

// statusFailure explains why a response status fails the check, or returns "".
// Without an expected status any 2xx or 3xx passes. A status_code assertion
// replaces that default, so it can accept codes the default would reject.
func statusFailure(monitor *model.Monitor, code, expected int) string {
	switch {
	case expected > 0 && code != expected:
		return fmt.Sprintf("expected status %d, got %d", expected, code)
	case expected == 0 && (code < 200 || code > 399) && !assertsStatusCode(monitor):
		return fmt.Sprintf("expected a 2xx or 3xx status, got %d", code)
	}
	return ""
}

func assertsStatusCode(monitor *model.Monitor) bool {
	set, err := assertion.Parse(monitor.Assertions)
	if err != nil {
		return false
	}
	for _, group := range set.Groups {
		for _, condition := range group.Conditions {
			if condition.Type == "status_code" {
				return true
			}
		}
	}
	return false
}

// applyHTTPProxy routes transport through proxyURL, if set. An HTTP proxy is
// given the target hostname, as for SOCKS5; callers validate the target and
// each redirect with validateProxiedURL.
func applyHTTPProxy(transport *http.Transport, proxyURL string, baseDial dialFunc, allowPrivate bool) {
	if proxyURL == "" {
		return
	}
	if socks := ProxyDialer(proxyURL, baseDial, allowPrivate); socks != nil {
		transport.DialContext = socks
	} else if pu := HTTPProxyURL(proxyURL); pu != nil {
		transport.Proxy = http.ProxyURL(pu)
	}
}

func redirectPolicy(maxRedirects int) func(*http.Request, []*http.Request) error {
	if maxRedirects == 0 {
		return func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		}
	}
	return func(_ *http.Request, via []*http.Request) error {
		// via includes the initial request. Its length is the number of
		// redirects including the candidate hop, which may reach the limit.
		if len(via) > maxRedirects {
			return fmt.Errorf("stopped after %d redirects", maxRedirects)
		}
		return nil
	}
}

// proxiedRedirectPolicy wraps next so every redirect target is checked
// against the private-address policy before it is requested via the proxy.
func proxiedRedirectPolicy(next func(*http.Request, []*http.Request) error, allowPrivate bool) func(*http.Request, []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		if err := next(req, via); err != nil {
			return err
		}
		return validateProxiedURL(req.Context(), req.URL, allowPrivate)
	}
}

func buildHTTPResult(resp *http.Response, elapsed int64, failure string) (*Result, error) {
	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyRead))
	if err != nil {
		return &Result{
			Status:       "down",
			ResponseTime: elapsed,
			StatusCode:   resp.StatusCode,
			Message:      fmt.Sprintf("response body read failed: %v", err),
		}, nil
	}

	h := sha256.Sum256(bodyBytes)
	status := "up"
	if failure != "" {
		status = "down"
	}

	result := &Result{
		Status:       status,
		ResponseTime: elapsed,
		StatusCode:   resp.StatusCode,
		Message:      failure,
		Body:         string(bodyBytes),
		BodyHash:     hex.EncodeToString(h[:]),
		Headers:      resp.Header,
	}

	if resp.TLS != nil && len(resp.TLS.PeerCertificates) > 0 {
		cert := resp.TLS.PeerCertificates[0]
		expiry := cert.NotAfter.Unix()
		result.CertExpiry = &expiry
		sum := sha256.Sum256(cert.Raw)
		result.CertFingerprint = hex.EncodeToString(sum[:])
	}
	return result, nil
}

func cacheBustURL(target string) string {
	// A fragment is never sent, and neither is what follows it.
	target, _, _ = strings.Cut(target, "#")
	sep := "?"
	if strings.Contains(target, "?") {
		sep = "&"
	}
	return target + sep + "_=" + strconv.FormatInt(time.Now().UnixNano(), 36)
}

func applyBodyAndHeaders(req *http.Request, settings model.HTTPSettings) {
	if settings.Body != "" {
		switch settings.BodyEncoding {
		case "xml":
			req.Header.Set("Content-Type", "application/xml")
		case "form":
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		case "json":
			req.Header.Set("Content-Type", "application/json")
		}
	}
	for k, v := range settings.Headers {
		setRequestHeader(req, k, v)
	}
}

// setRequestHeader sets a custom header. net/http sends Host from the request
// itself and ignores it among the headers.
func setRequestHeader(req *http.Request, key, value string) {
	if strings.EqualFold(key, "Host") {
		req.Host = value
		return
	}
	req.Header.Set(key, value)
}

func applyAuthentication(req *http.Request, settings model.HTTPSettings) {
	switch settings.AuthMethod {
	case "basic":
		if settings.BasicAuthUser != "" {
			req.SetBasicAuth(settings.BasicAuthUser, settings.BasicAuthPass)
		}
	case "bearer":
		if settings.BearerToken != "" {
			req.Header.Set("Authorization", "Bearer "+settings.BearerToken)
		}
	default:
		if settings.BasicAuthUser != "" {
			req.SetBasicAuth(settings.BasicAuthUser, settings.BasicAuthPass)
		}
	}
}

func fetchOAuth2Token(ctx context.Context, monitor *model.Monitor, settings model.HTTPSettings, allowPrivate bool) (string, error) {
	cached := oauth2TokenCache.get(monitor.ID)

	cached.mu.Lock()
	defer cached.mu.Unlock()

	// Jobs may outlive configuration reloads, and agents do not receive the web
	// cache-invalidation signal. Bind reuse to credentials, recipient and route.
	key, _ := json.Marshal([]string{monitor.Target, monitor.ProxyURL, settings.OAuth2TokenURL, settings.OAuth2ClientID, settings.OAuth2ClientSecret, settings.OAuth2Scopes, settings.OAuth2Audience, strconv.FormatBool(allowPrivate)})
	fingerprint := sha256.Sum256(key)
	if cached.configuration == fingerprint && cached.token != "" && time.Now().Before(cached.expiresAt.Add(-30*time.Second)) {
		return cached.token, nil
	}

	data := url.Values{
		"grant_type":    {"client_credentials"},
		"client_id":     {settings.OAuth2ClientID},
		"client_secret": {settings.OAuth2ClientSecret},
	}
	if settings.OAuth2Scopes != "" {
		data.Set("scope", settings.OAuth2Scopes)
	}
	if settings.OAuth2Audience != "" {
		data.Set("audience", settings.OAuth2Audience)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", settings.OAuth2TokenURL, strings.NewReader(data.Encode()))
	if err != nil {
		return "", fmt.Errorf("invalid token endpoint request")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	baseDial := directDialer(10*time.Second, allowPrivate)
	transport := &http.Transport{DialContext: baseDial, DisableKeepAlives: true, MaxResponseHeaderBytes: maxResponseHeaderBytes}
	applyHTTPProxy(transport, monitor.ProxyURL, baseDial, allowPrivate)
	if HTTPProxyURL(monitor.ProxyURL) != nil {
		req.Host = asciiHost(req.Host)
		if err := validateProxiedURL(ctx, req.URL, allowPrivate); err != nil {
			return "", fmt.Errorf("token endpoint is not allowed through the proxy")
		}
	}
	client := &http.Client{Timeout: 10 * time.Second, Transport: transport,
		// A redirect must not forward client credentials to another recipient.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("token endpoint request failed")
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("token endpoint returned status %d", resp.StatusCode)
	}

	var tokenResp struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBodyRead)).Decode(&tokenResp); err != nil {
		return "", fmt.Errorf("invalid token endpoint response")
	}
	if tokenResp.AccessToken == "" {
		return "", fmt.Errorf("empty access_token in response")
	}

	// Oversized tokens remain usable for this request without retaining an
	// arbitrary payload in the process-wide cache.
	if len(tokenResp.AccessToken) > maxCachedOAuthTokenBytes {
		cached.token = ""
		return tokenResp.AccessToken, nil
	}
	cached.token = tokenResp.AccessToken
	cached.configuration = fingerprint
	if tokenResp.ExpiresIn > 0 {
		// Bound the duration before conversion, avoiding integer overflow for
		// malformed servers and periodically refreshing long-lived tokens.
		cached.expiresAt = time.Now().Add(time.Duration(min(tokenResp.ExpiresIn, 86400)) * time.Second)
	} else {
		cached.expiresAt = time.Now().Add(time.Hour)
	}

	return cached.token, nil
}

func applyCertificates(tlsCfg *tls.Config, settings model.HTTPSettings) error {
	if settings.MTLSEnabled {
		cert, err := tls.X509KeyPair([]byte(settings.MTLSClientCert), []byte(settings.MTLSClientKey))
		if err != nil {
			return fmt.Errorf("parse client cert/key: %w", err)
		}
		tlsCfg.Certificates = []tls.Certificate{cert}
	}
	if settings.MTLSCACert != "" {
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM([]byte(settings.MTLSCACert)) {
			return fmt.Errorf("failed to parse CA certificate")
		}
		tlsCfg.RootCAs = pool
	}
	return nil
}

// ClearOAuth2TokenCache removes the cached token for a monitor (used when settings change).
func ClearOAuth2TokenCache(monitorID int64) {
	oauth2TokenCache.remove(monitorID)
}

func resolveMaxRedirects(s model.HTTPSettings) int {
	if s.FollowRedirects != nil && !*s.FollowRedirects {
		return 0
	}
	if s.MaxRedirects > 0 {
		return s.MaxRedirects
	}
	return 10
}
