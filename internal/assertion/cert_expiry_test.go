package assertion

import (
	"testing"
	"time"
)

func TestCertExpiryCountsWholeDays(t *testing.T) {
	now := time.Date(2026, 5, 4, 12, 0, 0, 0, time.UTC)
	original := _nowFunc
	t.Cleanup(func() { _nowFunc = original })
	_nowFunc = func() time.Time { return now }

	for _, tc := range []struct {
		left time.Duration
		want string
	}{
		{25 * time.Hour, "1"},
		{24 * time.Hour, "1"},
		{23 * time.Hour, "0"},
		{0, "0"},
		{-time.Second, "-1"},
		{-23 * time.Hour, "-1"},
		{-24 * time.Hour, "-1"},
		{-25 * time.Hour, "-2"},
	} {
		expiry := now.Add(tc.left).Unix()
		got := evalCertExpiry(Assertion{Type: "cert_expiry", Operator: "gte", Value: "0"}, &expiry)
		if got.Actual != tc.want || got.Pass != (tc.left >= 0) {
			t.Errorf("%s left: %s days, pass %v; want %s", tc.left, got.Actual, got.Pass, tc.want)
		}
	}
}
