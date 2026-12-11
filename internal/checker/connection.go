package checker

import (
	"context"
	"errors"
	"io"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/y0f/asura/v4/internal/model"
	"github.com/y0f/asura/v4/internal/safenet"
)

type dialFunc = func(ctx context.Context, network, addr string) (net.Conn, error)

// directDialer connects without a proxy, refusing private and reserved
// addresses unless allowPrivate is set.
func directDialer(timeout time.Duration, allowPrivate bool) dialFunc {
	return (&net.Dialer{Timeout: timeout, Control: safenet.MaybeDialControl(allowPrivate)}).DialContext
}

// withDefaultPort adds port to a target that has none. IPv6 addresses may come
// without brackets.
func withDefaultPort(target, port string) string {
	if _, _, err := net.SplitHostPort(target); err == nil {
		return target
	}
	return net.JoinHostPort(strings.Trim(target, "[]"), port)
}

// monitorDialer connects the way the monitor is configured to: through its
// SOCKS5 proxy if it has one, else directly.
func monitorDialer(monitor *model.Monitor, allowPrivate bool) dialFunc {
	dial := directDialer(time.Duration(monitor.Timeout)*time.Second, allowPrivate)
	if socks := ProxyDialer(monitor.ProxyURL, dial, allowPrivate); socks != nil {
		return socks
	}
	return dial
}

// requestError drops the URL that net/http puts in its errors. Request URLs
// can contain credentials, and check messages are stored and sent out.
func requestError(err error) error {
	if urlErr := (*url.Error)(nil); errors.As(err, &urlErr) {
		return urlErr.Err
	}
	return err
}

// closeConnOnCancel binds an established socket to the check's context.
// DialContext only covers connection establishment; deadlines alone do not
// interrupt a read when shutdown cancels a context before its deadline.
// Call the returned cleanup on every exit to detach the callback and close the
// socket. Network connections permit concurrent Close calls.
func closeConnOnCancel(ctx context.Context, conn io.Closer) func() {
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	return func() {
		stop()
		_ = conn.Close()
	}
}
