package redact

import "regexp"

var deliveryReasons = []struct {
	pattern *regexp.Regexp
	reason  string
}{
	{regexp.MustCompile(`returned status ([1-5]\d\d)\b`), "HTTP $1"},
	{regexp.MustCompile(`^smtp auth: `), "Sign-in refused by the mail server"},
	{regexp.MustCompile(`^(smtp greeting: )?[45]\d\d `), "Rejected by the mail server"},
	{regexp.MustCompile(`^delivery no longer applies`), "No longer needed"},
	{regexp.MustCompile(`^expired: `), "Could not be delivered in time"},
	{regexp.MustCompile(`blocked: `), "Address not allowed"},
	{regexp.MustCompile(`redirects are not allowed`), "The address redirects"},
	{regexp.MustCompile(`^no sender|(is|are) required$|^invalid \w+ settings`), "Channel settings are incomplete"},
	{regexp.MustCompile(`connection refused|actively refused`), "Connection refused"},
	{regexp.MustCompile(`no such host`), "Host name not found"},
	{regexp.MustCompile(`no route to host|network is unreachable`), "Host unreachable"},
	{regexp.MustCompile(`x509:|tls:|handshake|^starttls`), "Secure connection failed"},
	{regexp.MustCompile(`(?i)deadline exceeded|timeout|timed out`), "Timed out"},
	{regexp.MustCompile(`connection reset|broken pipe|(EOF$)`), "Connection closed"},
}

// DeliveryError says why a notification was not delivered. The stored error
// may quote an address or a provider's reply, so none of its text is repeated.
func DeliveryError(stored string) string {
	if stored == "" {
		return ""
	}
	for _, known := range deliveryReasons {
		if match := known.pattern.FindStringSubmatchIndex(stored); match != nil {
			return string(known.pattern.ExpandString(nil, known.reason, stored, match))
		}
	}
	return "Delivery failed"
}
