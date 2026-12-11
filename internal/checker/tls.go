package checker

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"fmt"
	"net"
	"time"

	"github.com/y0f/asura/v4/internal/model"
)

type TLSChecker struct {
	AllowPrivate bool
}

func (c *TLSChecker) Type() string { return "tls" }

func (c *TLSChecker) Check(ctx context.Context, monitor *model.Monitor) (*Result, error) {
	settings, err := decodeSettings[model.TLSSettings](monitor)
	if err != nil {
		return invalidSettings(err), nil
	}

	warnDays := settings.WarnDaysBefore
	if warnDays <= 0 {
		warnDays = 30
	}

	target := withDefaultPort(monitor.Target, "443")

	host, _, _ := net.SplitHostPort(target)

	dialFn := monitorDialer(monitor, c.AllowPrivate)

	start := time.Now()
	rawConn, err := dialFn(ctx, "tcp", target)
	if err != nil {
		return &Result{
			Status:       "down",
			ResponseTime: time.Since(start).Milliseconds(),
			Message:      fmt.Sprintf("TLS connection failed: %v", err),
		}, nil
	}

	defer closeConnOnCancel(ctx, rawConn)()
	tlsConn := tls.Client(rawConn, &tls.Config{ServerName: host})
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		return &Result{
			Status:       "down",
			ResponseTime: time.Since(start).Milliseconds(),
			Message:      fmt.Sprintf("TLS handshake failed: %v", err),
		}, nil
	}
	defer tlsConn.Close()
	elapsed := time.Since(start).Milliseconds()

	state := tlsConn.ConnectionState()

	if len(state.PeerCertificates) == 0 {
		return &Result{
			Status:       "down",
			ResponseTime: elapsed,
			Message:      "no certificates presented",
		}, nil
	}

	cert := state.PeerCertificates[0]
	expiry := cert.NotAfter
	expiryUnix := expiry.Unix()
	status, daysUntilExpiry := expiryStatus(expiry, time.Now(), warnDays)
	sum := sha256.Sum256(cert.Raw)
	fingerprint := hex.EncodeToString(sum[:])

	result := &Result{
		Status:          status,
		ResponseTime:    elapsed,
		CertExpiry:      &expiryUnix,
		CertFingerprint: fingerprint,
		Message:         fmt.Sprintf("cert expires in %d days (%s)", daysUntilExpiry, expiry.Format("2006-01-02")),
	}

	if status == "down" {
		result.Message = fmt.Sprintf("certificate expired on %s", expiry.Format("2006-01-02"))
	} else if status == "degraded" {
		result.Message = fmt.Sprintf("cert expires in %d days (warning threshold: %d)", daysUntilExpiry, warnDays)
	}

	return result, nil
}
