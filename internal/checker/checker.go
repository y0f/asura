package checker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync"

	"github.com/y0f/asura/v4/internal/model"
)

// Result holds the outcome of a protocol check.
type Result struct {
	Status          string // "up", "down", "degraded"
	ResponseTime    int64  // milliseconds
	StatusCode      int
	Message         string
	Headers         map[string][]string
	Body            string
	BodyHash        string
	CertExpiry      *int64 // unix timestamp
	CertFingerprint string // SHA-256 hex fingerprint of leaf cert
	DNSRecords      []string
}

// Checker performs a protocol-specific check against a target.
type Checker interface {
	// Type returns the protocol type this checker handles.
	Type() string
	// Check performs the health check.
	Check(ctx context.Context, monitor *model.Monitor) (*Result, error)
}

var errInternal = errors.New("the check failed because of an internal error")

// Run performs a check. A defect in c, such as a panic on a malformed reply,
// fails that one check instead of taking down the process.
func Run(ctx context.Context, c Checker, monitor *model.Monitor, logger *slog.Logger) (result *Result, err error) {
	defer func() {
		if cause := recover(); cause != nil {
			logger.Error("checker panicked", "type", monitor.Type, "monitor_id", monitor.ID,
				"panic", cause, "stack", string(debug.Stack()))
			result, err = nil, errInternal
		}
	}()
	result, err = c.Check(ctx, monitor)
	if result == nil && err == nil {
		return nil, errInternal
	}
	return result, err
}

// decodeSettings reads a monitor's protocol settings; a monitor without any
// uses the zero value.
func decodeSettings[T any](monitor *model.Monitor) (T, error) {
	var settings T
	if len(monitor.Settings) == 0 {
		return settings, nil
	}
	err := json.Unmarshal(monitor.Settings, &settings)
	return settings, err
}

func invalidSettings(err error) *Result {
	return &Result{Status: "down", Message: fmt.Sprintf("invalid settings: %v", err)}
}

// Registry holds all registered checkers by type.
type Registry struct {
	mu       sync.RWMutex
	checkers map[string]Checker
}

func NewRegistry() *Registry {
	return &Registry{checkers: make(map[string]Checker)}
}

func (r *Registry) Register(c Checker) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.checkers[c.Type()] = c
}

func (r *Registry) Get(typ string) (Checker, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	c, ok := r.checkers[typ]
	if !ok {
		return nil, fmt.Errorf("no checker registered for type: %s", typ)
	}
	return proxyChecked{Checker: c}, nil
}

// A configured proxy is a routing requirement. Unsupported or unresolved
// routes must never fall back to a direct connection in a protocol checker.
type proxyChecked struct{ Checker }

func (c proxyChecked) Check(ctx context.Context, monitor *model.Monitor) (*Result, error) {
	if err := validateMonitorProxy(monitor); err != nil {
		return nil, err
	}
	return c.Checker.Check(ctx, withASCIIHost(monitor))
}

// DefaultRegistry creates a registry with all built-in checkers.
func DefaultRegistry(commandAllowlist []string, allowPrivateTargets bool) *Registry {
	r := NewRegistry()
	r.Register(&HTTPChecker{AllowPrivate: allowPrivateTargets})
	r.Register(&TCPChecker{AllowPrivate: allowPrivateTargets})
	r.Register(&DNSChecker{AllowPrivate: allowPrivateTargets})
	r.Register(&ICMPChecker{AllowPrivate: allowPrivateTargets})
	r.Register(&TLSChecker{AllowPrivate: allowPrivateTargets})
	r.Register(&WebSocketChecker{AllowPrivate: allowPrivateTargets})
	r.Register(&CommandChecker{Allowlist: commandAllowlist})
	r.Register(&DockerChecker{})
	r.Register(&DomainChecker{AllowPrivate: allowPrivateTargets})
	r.Register(&GRPCChecker{AllowPrivate: allowPrivateTargets})
	r.Register(&MQTTChecker{AllowPrivate: allowPrivateTargets})
	r.Register(&SMTPChecker{AllowPrivate: allowPrivateTargets})
	r.Register(&SSHChecker{AllowPrivate: allowPrivateTargets})
	r.Register(&RedisChecker{AllowPrivate: allowPrivateTargets})
	r.Register(&PostgreSQLChecker{AllowPrivate: allowPrivateTargets})
	r.Register(&UDPChecker{AllowPrivate: allowPrivateTargets})
	r.Register(&HTTPMultiChecker{AllowPrivate: allowPrivateTargets})
	return r
}
