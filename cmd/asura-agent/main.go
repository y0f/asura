package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/y0f/asura/v4/internal/checker"
)

var version = "dev"

type job struct {
	ConfigRevision int64           `json:"config_revision"`
	ID             int64           `json:"id"`
	Name           string          `json:"name"`
	Type           string          `json:"type"`
	Target         string          `json:"target"`
	Interval       int             `json:"interval"`
	Timeout        int             `json:"timeout"`
	Settings       json.RawMessage `json:"settings"`
	// Assertions holds the status_code assertions, which decide whether the
	// check accepts codes outside 2xx and 3xx. The server evaluates them.
	Assertions json.RawMessage `json:"assertions,omitempty"`
}

type result struct {
	ConfigRevision  int64  `json:"config_revision"`
	MonitorID       int64  `json:"monitor_id"`
	Status          string `json:"status"`
	ResponseTime    int64  `json:"response_time"`
	StatusCode      int    `json:"status_code"`
	Message         string `json:"message"`
	BodyHash        string `json:"body_hash"`
	CertFingerprint string `json:"cert_fingerprint"`
	DNSRecords      string `json:"dns_records,omitempty"`
	// CheckedAt is when the check started. Results are posted in batches, so
	// the server uses it to ignore results older than its latest check.
	CheckedAt time.Time `json:"checked_at"`
}

func main() {
	serverURL := flag.String("server", "", "Asura server URL (e.g. https://monitor.example.com)")
	tokenFile := flag.String("token-file", "", "File containing the agent token (default: the "+tokenEnv+" environment variable)")
	tokenFlag := flag.String("token", "", "Not supported: command-line arguments are visible to other local users; use --token-file or "+tokenEnv)
	insecureHTTP := flag.Bool("insecure-http", false, "Allow a plain-HTTP server URL on a non-loopback host (sends the token unencrypted)")
	interval := flag.Duration("interval", 30*time.Second, "Poll interval")
	concurrency := flag.Int("concurrency", 10, "Maximum number of checks run at the same time")
	allowPrivate := flag.Bool("allow-private", false, "Allow checks against private, loopback and other reserved addresses")
	showVersion := flag.Bool("version", false, "Print version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Printf("asura-agent %s\n", version)
		os.Exit(0)
	}

	if *tokenFlag != "" {
		fmt.Fprintln(os.Stderr, "--token is not supported because command-line arguments are visible to other local users; set "+tokenEnv+" or use --token-file")
		os.Exit(1)
	}
	token, err := resolveToken(*tokenFile, os.Getenv(tokenEnv))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	server, err := validateServerURL(*serverURL, *insecureHTTP)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if *interval <= 0 || *concurrency <= 0 {
		fmt.Fprintln(os.Stderr, "interval and concurrency must be positive")
		os.Exit(1)
	}

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	a := newAgent(&http.Client{Timeout: 30 * time.Second}, server, token,
		checker.DefaultRegistry(nil, *allowPrivate), logger)
	a.concurrency = *concurrency

	logger.Info("starting asura-agent", "version", version, "server", a.server, "interval", interval.String(),
		"allow_private", *allowPrivate)

	// A signal cancels ctx, which aborts checks and requests in flight.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	ticker := time.NewTicker(*interval)
	defer ticker.Stop()

	a.run(ctx, ticker.C)
	logger.Info("shutting down")
}

const tokenEnv = "ASURA_AGENT_TOKEN"

// resolveToken reads the agent token from file when given, else from the
// environment value. Surrounding whitespace (such as a trailing newline) is
// ignored; an empty token is an error.
func resolveToken(file, env string) (string, error) {
	token := env
	if file != "" {
		data, err := os.ReadFile(file)
		if err != nil {
			return "", fmt.Errorf("read token file: %w", err)
		}
		token = string(data)
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return "", fmt.Errorf("agent token is required: set %s or use --token-file", tokenEnv)
	}
	if strings.ContainsAny(token, "\r\n\x00") {
		return "", errors.New("agent token must be a single line")
	}
	return token, nil
}

// validateServerURL accepts an absolute HTTPS URL, or plain HTTP to a loopback
// host. Other plain-HTTP URLs would send the token unencrypted and need
// insecureHTTP. The URL may not carry credentials, a query or a fragment.
func validateServerURL(raw string, insecureHTTP bool) (string, error) {
	if raw == "" {
		return "", errors.New("--server is required, e.g. --server https://monitor.example.com")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Opaque != "" {
		return "", fmt.Errorf("--server must be an absolute URL such as https://monitor.example.com")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("--server must not contain credentials, a query or a fragment")
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
	case "http":
		if !insecureHTTP && !isLoopbackHost(u.Hostname()) {
			return "", errors.New("--server uses plain HTTP, which would send the agent token unencrypted; use https:// or pass --insecure-http")
		}
	default:
		return "", errors.New("--server must use https://")
	}
	return strings.TrimRight(u.String(), "/"), nil
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func fetchJobs(ctx context.Context, client *http.Client, server, token string) ([]job, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server+"/api/v1/agent/jobs", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Agent-Token", token)

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		// A reverse proxy may echo credentials or private request data in its
		// error body. Never load that body into the agent's error/log output.
		return nil, fmt.Errorf("server returned %d", resp.StatusCode)
	}

	return decodeJobs(resp.Body, maxJobsBytes)
}

func decodeJobs(body io.Reader, limit int64) ([]job, error) {
	bounded := &io.LimitedReader{R: body, N: limit + 1}
	decoder := json.NewDecoder(bounded)
	var response *struct {
		Jobs []job `json:"jobs"`
	}
	err := decoder.Decode(&response)
	if bounded.N == 0 {
		return nil, fmt.Errorf("jobs response exceeds %d bytes", limit)
	}
	if err != nil {
		return nil, fmt.Errorf("decode jobs: %w", err)
	}
	if response == nil {
		return nil, errors.New("jobs response must contain one JSON object")
	}
	// Consume through EOF so a second JSON value or excessive trailing data
	// cannot bypass the size limit or hide a truncated job list.
	var extra struct{}
	err = decoder.Decode(&extra)
	if bounded.N == 0 {
		return nil, fmt.Errorf("jobs response exceeds %d bytes", limit)
	}
	if err != io.EOF {
		return nil, errors.New("jobs response must contain one JSON object")
	}
	seen := make(map[int64]struct{}, len(response.Jobs))
	for _, j := range response.Jobs {
		if j.ID <= 0 || j.ConfigRevision <= 0 {
			return nil, fmt.Errorf("job has no valid configuration revision; run matching server and agent releases")
		}
		if _, exists := seen[j.ID]; exists {
			return nil, fmt.Errorf("duplicate job for monitor %d", j.ID)
		}
		seen[j.ID] = struct{}{}
	}
	return response.Jobs, nil
}

// postResultBatch posts count results. It returns how many of them the server
// refused, such as those of monitors that were edited meanwhile, and the
// monitors whose results it failed to store.
func postResultBatch(ctx context.Context, client *http.Client, server, token string, body []byte, count int) (rejected int, failed []int64, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server+"/api/v1/agent/results", bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("X-Agent-Token", token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, nil, fmt.Errorf("server returned %d", resp.StatusCode)
	}
	var response struct {
		Accepted *int    `json:"accepted"`
		Failed   []int64 `json:"failed_monitors"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&response); err != nil {
		return 0, nil, fmt.Errorf("decode result acknowledgement: %w", err)
	}
	if response.Accepted == nil || *response.Accepted < 0 || *response.Accepted+len(response.Failed) > count {
		return 0, nil, fmt.Errorf("server returned an invalid result acknowledgement")
	}
	return count - *response.Accepted - len(response.Failed), response.Failed, nil
}
