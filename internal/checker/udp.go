package checker

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/y0f/asura/v4/internal/model"
)

type UDPChecker struct {
	AllowPrivate bool
}

func (c *UDPChecker) Type() string { return "udp" }

func (c *UDPChecker) Check(ctx context.Context, monitor *model.Monitor) (*Result, error) {
	settings, err := decodeSettings[model.UDPSettings](monitor)
	if err != nil {
		return invalidSettings(err), nil
	}

	timeout := time.Duration(monitor.Timeout) * time.Second
	dialFn := monitorDialer(monitor, c.AllowPrivate)

	start := time.Now()
	conn, err := dialFn(ctx, "udp", monitor.Target)
	elapsed := time.Since(start).Milliseconds()
	if err != nil {
		return &Result{Status: "down", ResponseTime: elapsed, Message: fmt.Sprintf("dial failed: %v", err)}, nil
	}
	defer closeConnOnCancel(ctx, conn)()
	conn.SetDeadline(time.Now().Add(timeout))

	sendData := settings.SendData
	if sendData == "" {
		sendData = "\n"
	}

	if _, err := conn.Write([]byte(sendData)); err != nil {
		return &Result{Status: "down", ResponseTime: elapsed, Message: fmt.Sprintf("send failed: %v", err)}, nil
	}

	if settings.ExpectData != "" {
		buf := make([]byte, 4096)
		n, err := conn.Read(buf)
		elapsed = time.Since(start).Milliseconds()
		if err != nil {
			return &Result{Status: "down", ResponseTime: elapsed, Message: fmt.Sprintf("no response: %v", err)}, nil
		}
		received := string(buf[:n])
		if !strings.Contains(received, settings.ExpectData) {
			return &Result{Status: "down", ResponseTime: elapsed, Message: "expected data not found"}, nil
		}
	}

	elapsed = time.Since(start).Milliseconds()
	return &Result{Status: "up", ResponseTime: elapsed, Message: "UDP OK"}, nil
}
