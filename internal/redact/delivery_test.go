package redact

import "testing"

func TestDeliveryErrorRepeatsNothingStored(t *testing.T) {
	for stored, want := range map[string]string{
		"":                            "",
		"webhook returned status 400": "HTTP 400",
		`webhook request failed: Post "https://hook.example/[redacted]": dial tcp 192.0.2.1:443: connect: connection refused`: "Connection refused",
		"smtp dial: dial tcp 192.0.2.1:25: i/o timeout":                                                                       "Timed out",
		`slack request failed: Post "https://hook.example/": context deadline exceeded`:                                       "Timed out",
		"550 5.1.1 secret@example.test: connection timed out, user unknown":                                                   "Rejected by the mail server",
		"smtp auth: 535 5.7.8 secret":                                    "Sign-in refused by the mail server",
		"expired: could not be sent within 24h0m0s":                      "Could not be delivered in time",
		`gotify request failed: Post "https://secret.example/": EOF`:     "Connection closed",
		"starttls failed: x509: certificate signed by unknown authority": "Secure connection failed",
		"matrix room_id is required":                                     "Channel settings are incomplete",
		"secret reply of a provider":                                     "Delivery failed",
	} {
		if got := DeliveryError(stored); got != want {
			t.Errorf("%q: got %q, want %q", stored, got, want)
		}
	}
}
