package httputil

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"math"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/y0f/asura/v4/internal/config"
	"github.com/y0f/asura/v4/internal/storage"
	"golang.org/x/time/rate"
)

type ContextKey string

const (
	CtxKeyRequestID        ContextKey = "request_id"
	CtxKeyAPIKey           ContextKey = "api_key"
	CtxKeySessionTokenHash ContextKey = "session_token_hash"
)

func GetRequestID(ctx context.Context) string {
	id, _ := ctx.Value(CtxKeyRequestID).(string)
	return id
}

func GetAPIKeyName(ctx context.Context) string {
	if key := GetAPIKey(ctx); key != nil {
		return key.Name
	}
	return ""
}

func GetAPIKey(ctx context.Context) *config.APIKeyConfig {
	key, _ := ctx.Value(CtxKeyAPIKey).(*config.APIKeyConfig)
	return key
}

func GenerateID() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}

type StatusWriter struct {
	http.ResponseWriter
	Code int
}

func (w *StatusWriter) WriteHeader(code int) {
	w.Code = code
	w.ResponseWriter.WriteHeader(code)
}

// Flush forwards to the underlying ResponseWriter so wrapping in StatusWriter
// doesn't strip http.Flusher — required for streaming responses (SSE).
func (w *StatusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap exposes the underlying writer to http.ResponseController.
func (w *StatusWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

// ParsePagination reads page and per_page for a web page, where a malformed
// value falls back to its default. API handlers use Query instead.
func ParsePagination(r *http.Request, defaultSize int) storage.Pagination {
	query := r.URL.Query()
	perPage, _ := strconv.Atoi(query.Get("per_page"))
	if perPage < 1 || perPage > maxPerPage {
		perPage = defaultSize
	}
	return storage.Pagination{Page: PageNumber(r, "page"), PerPage: perPage}
}

// PageNumber reads a 1-based page parameter of a web page. It fits 32 bits, so
// that offsets derived from it cannot overflow.
func PageNumber(r *http.Request, name string) int {
	page, err := strconv.ParseInt(r.URL.Query().Get(name), 10, 32)
	if err != nil || page < 1 {
		return 1
	}
	return int(page)
}

// ParseID returns the positive ID in the request path's {id}.
func ParseID(r *http.Request) (int64, error) {
	return ParsePathID(r, "id")
}

// ParsePathID reads a positive ID from the named path parameter.
func ParsePathID(r *http.Request, name string) (int64, error) {
	raw := r.PathValue(name)
	if raw == "" {
		return 0, fmt.Errorf("missing %s parameter", name)
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("invalid %s: %s", name, raw)
	}
	return id, nil
}

// ExtractIP returns the client address for rate limiting, logs and audit.
// Forwarding headers are honoured only from a trusted proxy. The proxy
// appends the address it received the request from to X-Forwarded-For, so
// the list is walked from the right past trusted proxies; entries further left
// are client-supplied and never used. X-Real-IP is used only when no
// X-Forwarded-For is present. Vendor headers such as CF-Connecting-IP are
// ignored because ordinary proxies pass them through from the client.
func ExtractIP(r *http.Request, trustedNets []net.IPNet) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}

	remoteIP := net.ParseIP(host)
	if remoteIP == nil || !IsTrusted(remoteIP, trustedNets) {
		return host
	}

	if values := r.Header.Values("X-Forwarded-For"); len(values) > 0 {
		client := host
		parts := strings.Split(strings.Join(values, ","), ",")
		for i := len(parts) - 1; i >= 0; i-- {
			parsed := net.ParseIP(strings.TrimSpace(parts[i]))
			if parsed == nil {
				// A trusted proxy only appends valid addresses; anything else
				// came from the client. Keep the last address a proxy vouched for.
				return client
			}
			client = parsed.String()
			if !IsTrusted(parsed, trustedNets) {
				return client
			}
		}
		return client
	}

	if realIP := net.ParseIP(strings.TrimSpace(r.Header.Get("X-Real-IP"))); realIP != nil {
		return realIP.String()
	}
	return host
}

func IsTrusted(ip net.IP, nets []net.IPNet) bool {
	for i := range nets {
		if nets[i].Contains(ip) {
			return true
		}
	}
	return false
}

// SameOrigin reports whether a browser sent r from a page of Asura. Browsers say
// so in Sec-Fetch-Site, but not over plain HTTP. There the page's origin must be
// the address r was sent to or externalURL, which a proxy may have hidden.
func SameOrigin(r *http.Request, externalURL string, trustedNets []net.IPNet) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" {
		return site == "same-origin" || site == "none"
	}
	origin := FormOrigin(r)
	if origin.Host == "" {
		return false
	}
	if external, err := url.Parse(externalURL); err == nil && origin.Scheme == external.Scheme && strings.EqualFold(origin.Host, external.Host) {
		return true
	}
	return strings.EqualFold(origin.Host, r.Host) || strings.EqualFold(origin.Host, forwardedHost(r, trustedNets))
}

// FormOrigin is the address of the page that sent a form, as its browser sees
// it. Without one it is empty.
func FormOrigin(r *http.Request) *url.URL {
	origin, err := url.Parse(cmp.Or(r.Header.Get("Origin"), r.Header.Get("Referer")))
	if err != nil {
		return &url.URL{}
	}
	return origin
}

// forwardedHost is the host a trusted proxy received the request for.
func forwardedHost(r *http.Request, trustedNets []net.IPNet) string {
	remote, _, _ := net.SplitHostPort(r.RemoteAddr)
	if ip := net.ParseIP(remote); ip != nil && IsTrusted(ip, trustedNets) {
		return r.Header.Get("X-Forwarded-Host")
	}
	return ""
}

type RateLimiter struct {
	mu       sync.Mutex
	visitors map[string]*rate.Limiter
	rate     rate.Limit
	burst    int
	done     chan struct{}
}

func NewRateLimiter(rps float64, burst int) *RateLimiter {
	rl := &RateLimiter{
		visitors: make(map[string]*rate.Limiter),
		rate:     rate.Limit(rps),
		burst:    burst,
		done:     make(chan struct{}),
	}
	go rl.cleanup()
	return rl
}

func (rl *RateLimiter) Stop() {
	close(rl.done)
}

func (rl *RateLimiter) cleanup() {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-rl.done:
			return
		case <-ticker.C:
			rl.evict()
		}
	}
}

// evict forgets clients whose bucket is full, so that a new one starts them
// with no more than they had.
func (rl *RateLimiter) evict() {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	for ip, limiter := range rl.visitors {
		if limiter.Tokens() >= float64(rl.burst) {
			delete(rl.visitors, ip)
		}
	}
}

// maxRateLimitVisitors bounds limiter memory. Once full, new clients share a
// single overflow bucket instead of growing the map, so address rotation can
// neither exhaust memory nor obtain a fresh budget per address.
const maxRateLimitVisitors = 100000

const overflowVisitorKey = "overflow" // never a valid address or prefix

// RateLimitKey groups a client address into the unit one client controls:
// an IPv4 address or an IPv6 /64, the smallest prefix normally assigned to a
// single host or subscriber. Unparseable values are used as given.
func RateLimitKey(ip string) string {
	parsed := net.ParseIP(ip)
	if parsed == nil {
		return ip
	}
	if v4 := parsed.To4(); v4 != nil {
		return v4.String()
	}
	return parsed.Mask(net.CIDRMask(64, 128)).String() + "/64"
}

func (rl *RateLimiter) GetLimiter(ip string) *rate.Limiter {
	key := RateLimitKey(ip)
	rl.mu.Lock()
	defer rl.mu.Unlock()

	if _, known := rl.visitors[key]; !known && len(rl.visitors) >= maxRateLimitVisitors {
		key = overflowVisitorKey
	}
	limiter, known := rl.visitors[key]
	if !known {
		limiter = rate.NewLimiter(rl.rate, rl.burst)
		rl.visitors[key] = limiter
	}
	return limiter
}

func (rl *RateLimiter) Allow(ip string) bool {
	return rl.GetLimiter(ip).Allow()
}

// LimitFailures runs attempt unless ip is rate limited and charges ip a token
// only if attempt fails, so successful attempts never use up the limit. It
// reports whether attempt succeeded and whether ip was limited, in which case
// attempt is not run at all: a throttled client cannot test a guess.
func (rl *RateLimiter) LimitFailures(ip string, attempt func() bool) (ok, limited bool) {
	lim := rl.GetLimiter(ip)
	if lim.Tokens() < 1 {
		return false, true
	}
	if attempt() {
		return true, false
	}
	// Reserve, unlike Allow, always charges the token: concurrent failures
	// may overdraw the bucket, which then delays the client's next attempts.
	lim.Reserve()
	return false, false
}

// RetryAfter sets the Retry-After header of a response that refuses ip to the
// number of seconds until its next attempt can succeed.
func (rl *RateLimiter) RetryAfter(w http.ResponseWriter, ip string) {
	missing := 1 - rl.GetLimiter(ip).Tokens()
	seconds := math.Ceil(missing / float64(rl.rate))
	w.Header().Set("Retry-After", strconv.Itoa(int(max(1, seconds))))
}

func (rl *RateLimiter) Middleware(trustedNets []net.IPNet) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ip := ExtractIP(r, trustedNets)
			if !rl.Allow(ip) {
				rl.RetryAfter(w, ip)
				WriteError(w, http.StatusTooManyRequests, "rate limit exceeded")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// OverallStatus is the worst status of monitors that have one. A monitor that
// has not been checked yet says nothing about the others.
func OverallStatus(monitors []*storage.Monitor) string {
	overall := "unknown"
	for _, m := range monitors {
		switch m.Status {
		case "down":
			return "major_outage"
		case "degraded":
			overall = "degraded"
		case "up":
			if overall == "unknown" {
				overall = "operational"
			}
		}
	}
	return overall
}
