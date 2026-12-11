package checker

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/y0f/asura/v4/internal/model"
)

type TCPChecker struct {
	AllowPrivate bool
}

func (c *TCPChecker) Type() string { return "tcp" }

func (c *TCPChecker) Check(ctx context.Context, monitor *model.Monitor) (*Result, error) {
	settings, err := decodeSettings[model.TCPSettings](monitor)
	if err != nil {
		return invalidSettings(err), nil
	}

	timeout := time.Duration(monitor.Timeout) * time.Second
	dialFn := monitorDialer(monitor, c.AllowPrivate)

	start := time.Now()
	conn, err := dialFn(ctx, "tcp", monitor.Target)
	elapsed := time.Since(start).Milliseconds()

	if err != nil {
		return &Result{
			Status:       "down",
			ResponseTime: elapsed,
			Message:      fmt.Sprintf("connection failed: %v", err),
		}, nil
	}
	defer closeConnOnCancel(ctx, conn)()

	conn.SetDeadline(time.Now().Add(timeout))

	if settings.SendData != "" {
		_, err := conn.Write([]byte(settings.SendData))
		if err != nil {
			return &Result{
				Status:       "down",
				ResponseTime: elapsed,
				Message:      fmt.Sprintf("send failed: %v", err),
			}, nil
		}
	}

	if settings.ExpectData != "" {
		buf := make([]byte, 4096)
		matched := false
		for total := 0; total < len(buf); {
			n, err := conn.Read(buf[total:])
			total += n
			if strings.Contains(string(buf[:total]), settings.ExpectData) {
				matched = true
				break
			}
			if err != nil {
				return &Result{
					Status:       "down",
					ResponseTime: elapsed,
					Message:      fmt.Sprintf("read failed: %v", err),
				}, nil
			}
		}
		if !matched {
			return &Result{
				Status:       "down",
				ResponseTime: elapsed,
				Message:      "expected data not found in response",
			}, nil
		}
	}

	return &Result{
		Status:       "up",
		ResponseTime: elapsed,
		Message:      "connection successful",
	}, nil
}
