package checker

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/y0f/asura/v4/internal/model"
)

type WebSocketChecker struct {
	AllowPrivate bool
}

func (c *WebSocketChecker) Type() string { return "websocket" }

// websocketHeaders separates a custom Host from the other headers; the
// library sends it on its own.
func websocketHeaders(headers map[string]string) (host string, header http.Header) {
	header = make(http.Header, len(headers))
	for k, v := range headers {
		if strings.EqualFold(k, "Host") {
			host = v
			continue
		}
		header.Set(k, v)
	}
	return host, header
}

func (c *WebSocketChecker) Check(ctx context.Context, monitor *model.Monitor) (*Result, error) {
	settings, err := decodeSettings[model.WebSocketSettings](monitor)
	if err != nil {
		return invalidSettings(err), nil
	}

	timeout := time.Duration(monitor.Timeout) * time.Second
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	target := monitor.Target
	host, header := websocketHeaders(settings.Headers)
	if HTTPProxyURL(monitor.ProxyURL) != nil {
		if u, perr := url.Parse(target); perr == nil {
			if err := validateProxiedURL(ctx, u, c.AllowPrivate); err != nil {
				return &Result{Status: "down", Message: err.Error()}, nil
			}
			host = asciiHost(host)
			if err := validateProxiedHost(u, host); err != nil {
				return &Result{Status: "down", Message: err.Error()}, nil
			}
			target = u.String()
		}
	}
	baseDial := directDialer(timeout, c.AllowPrivate)
	transport := &http.Transport{DialContext: baseDial, MaxResponseHeaderBytes: maxResponseHeaderBytes}
	defer transport.CloseIdleConnections()
	applyHTTPProxy(transport, monitor.ProxyURL, baseDial, c.AllowPrivate)

	// websocket.Dial installs its own redirect hook, so an explicit ceiling
	// is needed to retain net/http's usual ten-hop bound. HTTP proxies also
	// need destination validation on every hop, before the proxy connects.
	checkRedirect := redirectPolicy(10)
	if HTTPProxyURL(monitor.ProxyURL) != nil {
		checkRedirect = proxiedRedirectPolicy(checkRedirect, c.AllowPrivate)
	}
	opts := &websocket.DialOptions{
		HTTPClient: &http.Client{Transport: transport, CheckRedirect: checkRedirect},
		HTTPHeader: header,
		Host:       host,
	}

	start := time.Now()
	conn, _, err := websocket.Dial(ctx, target, opts) //nolint:bodyclose // Dial closes it.
	elapsed := time.Since(start).Milliseconds()

	if err != nil {
		return &Result{
			Status:       "down",
			ResponseTime: elapsed,
			Message:      fmt.Sprintf("WebSocket dial failed: %v", requestError(err)),
		}, nil
	}
	defer func() { _ = conn.CloseNow() }()
	conn.SetReadLimit(maxBodyRead)

	if settings.SendMessage != "" {
		err := conn.Write(ctx, websocket.MessageText, []byte(settings.SendMessage))
		if err != nil {
			return &Result{
				Status:       "down",
				ResponseTime: elapsed,
				Message:      fmt.Sprintf("WebSocket write failed: %v", err),
			}, nil
		}
	}

	if settings.ExpectReply != "" {
		_, msg, err := conn.Read(ctx)
		if err != nil {
			return &Result{
				Status:       "down",
				ResponseTime: elapsed,
				Message:      fmt.Sprintf("WebSocket read failed: %v", err),
			}, nil
		}
		if !strings.Contains(string(msg), settings.ExpectReply) {
			return &Result{
				Status:       "down",
				ResponseTime: elapsed,
				Message:      "expected reply not found in WebSocket message",
			}, nil
		}
	}

	// The probe is complete. CloseNow in the defer releases the socket without
	// starting the library's independent five-second close-handshake timeout.

	return &Result{
		Status:       "up",
		ResponseTime: time.Since(start).Milliseconds(),
		Message:      "WebSocket connection successful",
	}, nil
}
