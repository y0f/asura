package checker

import (
	"context"
	"testing"
)

func TestWithDefaultPort(t *testing.T) {
	for target, want := range map[string]string{
		"db.test":      "db.test:6379",
		"db.test:1":    "db.test:1",
		"192.0.2.1":    "192.0.2.1:6379",
		"2001:db8::1":  "[2001:db8::1]:6379",
		"[2001:db8::]": "[2001:db8::]:6379",
		"[::1]:1":      "[::1]:1",
	} {
		if got := withDefaultPort(target, "6379"); got != want {
			t.Errorf("%s: got %s, want %s", target, got, want)
		}
	}
}

func TestProxiedTargetsWithoutPortArePrivateToo(t *testing.T) {
	for _, target := range []string{"[::1]", "[::1]:80", "127.0.0.1", "[fd00::1]", "[::ffff:127.0.0.1]"} {
		if err := validateProxyTarget(context.Background(), target, false); err == nil {
			t.Errorf("%s is not blocked", target)
		}
	}
	if err := validateProxyTarget(context.Background(), "[2606:4700::1111]", false); err != nil {
		t.Error(err)
	}
}
