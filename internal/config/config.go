package config

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type Config struct {
	Server        ServerConfig        `yaml:"server"`
	Database      DatabaseConfig      `yaml:"database"`
	Auth          AuthConfig          `yaml:"auth"`
	Monitor       MonitorConfig       `yaml:"monitor"`
	Logging       LoggingConfig       `yaml:"logging"`
	Subscriptions SubscriptionsConfig `yaml:"subscriptions"`

	trustedNets []net.IPNet
}

type SubscriptionsConfig struct {
	Enabled bool       `yaml:"enabled"`
	SMTP    SMTPConfig `yaml:"smtp"`
}

type SMTPConfig struct {
	Host     string `yaml:"host"`
	Port     int    `yaml:"port"`
	Username string `yaml:"username"`
	Password string `yaml:"password"`
	From     string `yaml:"from"`
	TLSMode  string `yaml:"tls_mode"`
}

type ServerConfig struct {
	Listen          string        `yaml:"listen"`
	TLSCert         string        `yaml:"tls_cert"`
	TLSKey          string        `yaml:"tls_key"`
	ReadTimeout     time.Duration `yaml:"read_timeout"`
	WriteTimeout    time.Duration `yaml:"write_timeout"`
	IdleTimeout     time.Duration `yaml:"idle_timeout"`
	MaxBodySize     int64         `yaml:"max_body_size"`
	CORSOrigins     []string      `yaml:"cors_origins"`
	RateLimitPerSec float64       `yaml:"rate_limit_per_sec"`
	RateLimitBurst  int           `yaml:"rate_limit_burst"`
	WebUIEnabled    *bool         `yaml:"web_ui_enabled"`
	FrameAncestors  []string      `yaml:"frame_ancestors"`
	BasePath        string        `yaml:"base_path"`
	ExternalURL     string        `yaml:"external_url"`
	TrustedProxies  []string      `yaml:"trusted_proxies"`
}

type DatabaseConfig struct {
	Driver                  string        `yaml:"driver"`
	Path                    string        `yaml:"path"`
	DSN                     string        `yaml:"dsn"`
	MaxReadConns            int           `yaml:"max_read_conns"`
	RetentionDays           int           `yaml:"retention_days"`
	RetentionPeriod         time.Duration `yaml:"retention_period"`
	RequestLogRetentionDays int           `yaml:"request_log_retention_days"`
	EncryptionKey           string        `yaml:"encryption_key"`
}

type AuthConfig struct {
	APIKeys []APIKeyConfig `yaml:"api_keys"`
	Roles   []RoleConfig   `yaml:"roles,omitempty"`
	Session SessionConfig  `yaml:"session"`
	Login   LoginConfig    `yaml:"login"`
	TOTP    TOTPConfig     `yaml:"totp"`
}

type TOTPConfig struct {
	Required bool `yaml:"required"`
}

type SessionConfig struct {
	Lifetime     time.Duration `yaml:"lifetime"`
	CookieSecure bool          `yaml:"cookie_secure"`
}

type LoginConfig struct {
	RateLimitPerSec float64 `yaml:"rate_limit_per_sec"`
	RateLimitBurst  int     `yaml:"rate_limit_burst"`
}

type APIKeyConfig struct {
	Name         string              `yaml:"name"`
	Hash         string              `yaml:"hash"`
	Role         string              `yaml:"role,omitempty"`
	SuperAdmin   bool                `yaml:"super_admin,omitempty"`
	Permissions  []string            `yaml:"permissions,omitempty"`
	RoleBindings []RoleBindingConfig `yaml:"role_bindings,omitempty"`
	TOTP         bool                `yaml:"totp,omitempty"`

	// Compiled role grants belong to a validated, immutable configuration.
	roleGrants map[string]MonitorAccess
}

type MonitorConfig struct {
	Workers                int           `yaml:"workers"`
	DefaultTimeout         time.Duration `yaml:"default_timeout"`
	DefaultInterval        time.Duration `yaml:"default_interval"`
	FailureThreshold       int           `yaml:"failure_threshold"`
	SuccessThreshold       int           `yaml:"success_threshold"`
	CommandAllowlist       []string      `yaml:"command_allowlist"`
	DockerSockets          []string      `yaml:"docker_sockets"`
	PrivateSMTPHosts       []string      `yaml:"private_smtp_hosts"`
	HeartbeatCheckInterval time.Duration `yaml:"heartbeat_check_interval"`
	AllowPrivateTargets    bool          `yaml:"allow_private_targets"`
	AdaptiveIntervals      bool          `yaml:"adaptive_intervals"`
}

type LoggingConfig struct {
	Level  string `yaml:"level"`
	Format string `yaml:"format"` // "text" or "json"
}

func Defaults() *Config {
	return &Config{
		Server: ServerConfig{
			Listen:          "127.0.0.1:8090",
			ReadTimeout:     30 * time.Second,
			WriteTimeout:    30 * time.Second,
			IdleTimeout:     120 * time.Second,
			MaxBodySize:     1 << 20, // 1MB
			RateLimitPerSec: 30,
			RateLimitBurst:  60,
		},
		Database: DatabaseConfig{
			Driver:                  "sqlite",
			Path:                    "asura.db",
			MaxReadConns:            4,
			RetentionDays:           90,
			RetentionPeriod:         1 * time.Hour,
			RequestLogRetentionDays: 7,
		},
		Auth: AuthConfig{
			Session: SessionConfig{
				Lifetime:     24 * time.Hour,
				CookieSecure: true,
			},
			Login: LoginConfig{
				RateLimitPerSec: 0.2,
				RateLimitBurst:  5,
			},
		},
		Monitor: MonitorConfig{
			Workers:                50,
			DefaultTimeout:         10 * time.Second,
			DefaultInterval:        60 * time.Second,
			FailureThreshold:       3,
			SuccessThreshold:       1,
			HeartbeatCheckInterval: 30 * time.Second,
			AdaptiveIntervals:      true,
		},
		Logging: LoggingConfig{
			Level:  "info",
			Format: "text",
		},
	}
}

var envReference = regexp.MustCompile(`\$\$|\$\{[A-Za-z_][A-Za-z0-9_]*\}|\$[A-Za-z_][A-Za-z0-9_]*`)

// expandEnv replaces ${NAME} with the environment variable's value, or with
// nothing when it is not set. $NAME is replaced only when the variable is set,
// because a password may contain a dollar sign. $$ is a literal dollar sign.
func expandEnv(text string) string {
	return envReference.ReplaceAllStringFunc(text, func(reference string) string {
		if reference == "$$" {
			return "$"
		}
		if name, braced := strings.CutPrefix(reference, "${"); braced {
			return os.Getenv(strings.TrimSuffix(name, "}"))
		}
		if value, set := os.LookupEnv(reference[1:]); set {
			return value
		}
		return reference
	})
}

func Load(path string) (*Config, error) {
	cfg := Defaults()

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}

	data = []byte(expandEnv(string(data)))
	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	warnUnknownKeys(data)

	cfg.roundDefaultTimeout()
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("validate config: %w", err)
	}

	cfg.Server.BasePath = NormalizeBasePath(cfg.Server.BasePath)

	nets, err := parseTrustedProxies(cfg.Server.TrustedProxies)
	if err != nil {
		return nil, fmt.Errorf("parse trusted_proxies: %w", err)
	}
	cfg.trustedNets = nets

	return cfg, nil
}

var unknownKey = regexp.MustCompile(`(?s)^line (\d+): field (.*) not found in type `)

// warnUnknownKeys reads the file again, because the decoder reports unknown keys
// only as errors. An upgrade that removes a setting must not stop the server.
func warnUnknownKeys(data []byte) {
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	var problems *yaml.TypeError
	if !errors.As(decoder.Decode(new(Config)), &problems) {
		return
	}
	for _, problem := range problems.Errors {
		if match := unknownKey.FindStringSubmatch(problem); match != nil {
			slog.Warn("ignoring an unknown key in the configuration file", "key", match[2], "line", match[1])
		}
	}
}

func (c *Config) Validate() error {
	if err := c.validateServer(); err != nil {
		return err
	}
	if err := c.validateDatabase(); err != nil {
		return err
	}
	if err := c.validateMonitorConfig(); err != nil {
		return err
	}
	if err := c.validateAuth(); err != nil {
		return err
	}
	if err := validateRolesAndAPIKeys(c.Auth.Roles, c.Auth.APIKeys); err != nil {
		return err
	}
	if err := c.validateSubscriptions(); err != nil {
		return err
	}
	return validateLogLevel(c.Logging.Level)
}

// validateSubscriptions refuses a mistyped tls_mode, which would otherwise
// allow mail to be sent without encryption.
func (c *Config) validateSubscriptions() error {
	if !c.Subscriptions.Enabled {
		return nil
	}
	switch c.Subscriptions.SMTP.TLSMode {
	case "", "none", "starttls", "starttls_required", "smtps":
		return nil
	}
	return fmt.Errorf("subscriptions.smtp.tls_mode must be none, starttls, starttls_required or smtps")
}

func (c *Config) validateAuth() error {
	if c.Auth.Session.Lifetime < time.Minute {
		return fmt.Errorf("auth.session.lifetime must be at least 1m")
	}
	if c.Auth.Login.RateLimitPerSec <= 0 {
		return fmt.Errorf("auth.login.rate_limit_per_sec must be positive")
	}
	if c.Auth.Login.RateLimitBurst <= 0 {
		return fmt.Errorf("auth.login.rate_limit_burst must be positive")
	}
	return nil
}

func (c *Config) validateServer() error {
	if c.Server.Listen == "" {
		return fmt.Errorf("server.listen is required")
	}
	if (c.Server.TLSCert == "") != (c.Server.TLSKey == "") {
		return fmt.Errorf("server.tls_cert and server.tls_key must be set together")
	}
	if c.Server.MaxBodySize <= 0 {
		return fmt.Errorf("server.max_body_size must be positive")
	}
	if c.Server.RateLimitPerSec <= 0 {
		return fmt.Errorf("server.rate_limit_per_sec must be positive")
	}
	if c.Server.RateLimitBurst <= 0 {
		return fmt.Errorf("server.rate_limit_burst must be positive")
	}
	if c.Server.ExternalURL != "" {
		u, err := url.Parse(c.Server.ExternalURL)
		if err != nil || u.Scheme == "" || u.Host == "" {
			return fmt.Errorf("server.external_url must be an absolute URL (e.g. https://example.com)")
		}
	}
	if bp := c.Server.BasePath; bp != "" {
		if strings.Contains(bp, "..") || strings.Contains(bp, "?") || strings.Contains(bp, "#") || strings.Contains(bp, "\\") {
			return fmt.Errorf("server.base_path contains invalid characters")
		}
	}
	return nil
}

func (c *Config) validateDatabase() error {
	switch c.Database.Driver {
	case "", "sqlite":
		if c.Database.Path == "" {
			return fmt.Errorf("database.path is required for SQLite")
		}
		if c.Database.DSN != "" {
			return fmt.Errorf("database.dsn is only supported by PostgreSQL")
		}
	case "postgres":
		if strings.TrimSpace(c.Database.DSN) == "" {
			return fmt.Errorf("database.dsn is required for PostgreSQL")
		}
	default:
		return fmt.Errorf("database.driver must be sqlite or postgres")
	}
	if c.Database.MaxReadConns <= 0 {
		return fmt.Errorf("database.max_read_conns must be positive")
	}
	if c.Database.RetentionDays <= 0 {
		return fmt.Errorf("database.retention_days must be positive")
	}
	if c.Database.RequestLogRetentionDays <= 0 {
		return fmt.Errorf("database.request_log_retention_days must be positive")
	}
	if c.Database.RetentionPeriod <= 0 {
		return fmt.Errorf("database.retention_period must be positive")
	}
	return nil
}

const maxDefaultTimeout = 300 * time.Second

// roundDefaultTimeout keeps a value that earlier versions accepted, and that
// no monitor can have, from stopping the server.
func (c *Config) roundDefaultTimeout() {
	timeout := c.Monitor.DefaultTimeout
	if timeout <= 0 {
		return
	}
	rounded := maxDefaultTimeout
	if timeout < maxDefaultTimeout {
		rounded = (timeout + time.Second - 1).Truncate(time.Second)
	}
	if rounded != timeout {
		slog.Warn("monitor.default_timeout must be 1 to 300 whole seconds", "configured", timeout, "used", rounded)
		c.Monitor.DefaultTimeout = rounded
	}
}

func (c *Config) validateMonitorConfig() error {
	if c.Monitor.Workers <= 0 {
		return fmt.Errorf("monitor.workers must be positive")
	}
	if timeout := c.Monitor.DefaultTimeout; timeout < time.Second || timeout > maxDefaultTimeout || timeout%time.Second != 0 {
		return fmt.Errorf("monitor.default_timeout must be 1 to 300 whole seconds")
	}
	if c.Monitor.DefaultInterval < 5*time.Second {
		return fmt.Errorf("monitor.default_interval must be at least 5s")
	}
	if c.Monitor.HeartbeatCheckInterval <= 0 {
		return fmt.Errorf("monitor.heartbeat_check_interval must be positive")
	}
	if c.Monitor.FailureThreshold <= 0 {
		return fmt.Errorf("monitor.failure_threshold must be positive")
	}
	if c.Monitor.SuccessThreshold <= 0 {
		return fmt.Errorf("monitor.success_threshold must be positive")
	}
	for i, socket := range c.Monitor.DockerSockets {
		if !filepath.IsAbs(socket) || filepath.Clean(socket) != socket {
			return fmt.Errorf("monitor.docker_sockets[%d] must be a clean absolute path", i)
		}
	}
	return nil
}

func validateLogLevel(level string) error {
	switch strings.ToLower(level) {
	case "debug", "info", "warn", "error":
		return nil
	default:
		return fmt.Errorf("logging.level must be one of: debug, info, warn, error")
	}
}

// MinAPIKeyLength is the shortest key --hash-key accepts. API keys are hashed
// with unsalted SHA-256 for constant-time lookup, which is only safe for
// high-entropy random keys such as the ones --setup generates.
const MinAPIKeyLength = 32

// CheckAPIKeyStrength rejects keys too short or too repetitive to resist an
// offline guess against a leaked hash.
func CheckAPIKeyStrength(key string) error {
	if len(key) < MinAPIKeyLength {
		return fmt.Errorf("API key must be at least %d characters", MinAPIKeyLength)
	}
	distinct := make(map[rune]struct{})
	for _, r := range key {
		distinct[r] = struct{}{}
	}
	if len(distinct) < 10 {
		return fmt.Errorf("API key is not random enough")
	}
	return nil
}

func HashAPIKey(key string) string {
	h := sha256.Sum256([]byte(key))
	return hex.EncodeToString(h[:])
}

func (c *Config) IsWebUIEnabled() bool {
	if c.Server.WebUIEnabled == nil {
		return true
	}
	return *c.Server.WebUIEnabled
}

// LookupAPIKeyByName finds an API key config by its name.
func (c *Config) LookupAPIKeyByName(name string) *APIKeyConfig {
	for i := range c.Auth.APIKeys {
		if c.Auth.APIKeys[i].Name == name {
			return &c.Auth.APIKeys[i]
		}
	}
	return nil
}

// LookupAPIKey checks if the given key matches any configured API key
// and returns the key config if found.
func (c *Config) LookupAPIKey(key string) (*APIKeyConfig, bool) {
	hash := HashAPIKey(key)
	for i := range c.Auth.APIKeys {
		if subtle.ConstantTimeCompare([]byte(c.Auth.APIKeys[i].Hash), []byte(hash)) == 1 {
			return &c.Auth.APIKeys[i], true
		}
	}
	return nil, false
}

func NormalizeBasePath(s string) string {
	// A path that starts with two slashes would name another host.
	s = strings.Trim(strings.TrimSpace(s), `/\`)
	if s == "" {
		return ""
	}
	return "/" + s
}

func (c *Config) IsTrustedProxy(ip net.IP) bool {
	for i := range c.trustedNets {
		if c.trustedNets[i].Contains(ip) {
			return true
		}
	}
	return false
}

func (c *Config) TrustedNets() []net.IPNet {
	return c.trustedNets
}

func (c *Config) ResolvedExternalURL() string {
	if c.Server.ExternalURL != "" {
		return strings.TrimRight(c.Server.ExternalURL, "/")
	}
	return c.defaultExternalURL()
}

// AlertURL is the address that alerts link to. It is empty while external_url
// is unset or the default, which often works only on the server itself, and
// without the web interface, which has the pages.
func (c *Config) AlertURL() string {
	external := c.ResolvedExternalURL()
	if !c.IsWebUIEnabled() || external == c.defaultExternalURL() {
		return ""
	}
	u, err := url.Parse(external)
	if err != nil {
		return ""
	}
	// Alerts add a path to it.
	u.RawQuery, u.Fragment, u.ForceQuery = "", "", false
	return strings.TrimRight(u.String(), "/")
}

func (c *Config) defaultExternalURL() string {
	listen := c.Server.Listen
	if host, port, err := net.SplitHostPort(listen); err == nil && (host == "" || net.ParseIP(host).IsUnspecified()) {
		listen = net.JoinHostPort("localhost", port)
	}
	scheme := "http://"
	if c.Server.TLSCert != "" {
		scheme = "https://"
	}
	return scheme + listen + c.Server.BasePath
}

func parseTrustedProxies(proxies []string) ([]net.IPNet, error) {
	var nets []net.IPNet
	for _, p := range proxies {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if !strings.Contains(p, "/") {
			ip := net.ParseIP(p)
			if ip == nil {
				return nil, fmt.Errorf("invalid IP: %s", p)
			}
			if ip.To4() != nil {
				p += "/32"
			} else {
				p += "/128"
			}
		}
		_, ipNet, err := net.ParseCIDR(p)
		if err != nil {
			return nil, fmt.Errorf("invalid CIDR: %s", p)
		}
		nets = append(nets, *ipNet)
	}
	return nets, nil
}
