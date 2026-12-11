package notifier

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"
)

var (
	errRedirect       = errors.New("notification redirects are not allowed")
	errSenderPanicked = errors.New("notification sender panicked")
	// errSkip ends a delivery that has become pointless, such as a reminder
	// for an incident that is no longer open.
	errSkip = errors.New("delivery no longer applies")
)

// deliveryError carries how a failed attempt should be followed up. Errors
// without one are worth retrying.
type deliveryError struct {
	err         error
	permanent   bool
	rateLimited bool
	retryAfter  time.Duration
}

func (e *deliveryError) Error() string { return e.err.Error() }
func (e *deliveryError) Unwrap() error { return e.err }

// permanent marks an error that the same message will meet again.
func permanent(err error) error { return &deliveryError{err: err, permanent: true} }

func isPermanent(err error) bool {
	var e *deliveryError
	return errors.As(err, &e) && e.permanent
}

func isRateLimited(err error) bool {
	var e *deliveryError
	return errors.As(err, &e) && e.rateLimited
}

func retryAfter(err error) time.Duration {
	var e *deliveryError
	if errors.As(err, &e) {
		return e.retryAfter
	}
	return 0
}

// maxResponseBytes bounds how much of a provider response is read to let its
// connection be reused.
const maxResponseBytes = 64 << 10

// postJSON posts body to url. headers alternates names and values.
func postJSON(ctx context.Context, provider, url string, allowPrivate bool, body any, headers ...string) error {
	encoded, err := json.Marshal(body)
	if err != nil {
		return permanent(fmt.Errorf("encode %s message: %w", provider, err))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(encoded))
	if err != nil {
		return permanent(fmt.Errorf("create %s request: %w", provider, err))
	}
	req.Header.Set("Content-Type", "application/json")
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	return post(newHTTPClient(allowPrivate), req, provider)
}

// post sends a provider request and classifies a failure.
func post(client *http.Client, req *http.Request, provider string) error {
	resp, err := client.Do(req)
	if errors.Is(err, errRedirect) {
		return permanent(fmt.Errorf("%s request failed: %w", provider, err))
	}
	if err != nil {
		return fmt.Errorf("%s request failed: %w", provider, err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxResponseBytes))

	code := resp.StatusCode
	if code >= http.StatusOK && code < http.StatusMultipleChoices {
		return nil
	}
	temporary := code >= http.StatusInternalServerError || code == http.StatusRequestTimeout ||
		code == http.StatusTooEarly || code == http.StatusTooManyRequests
	return &deliveryError{
		err:         fmt.Errorf("%s returned status %d", provider, code),
		permanent:   !temporary,
		rateLimited: code == http.StatusTooManyRequests,
		retryAfter:  parseRetryAfter(resp.Header.Get("Retry-After"), time.Now()),
	}
}

func parseRetryAfter(value string, now time.Time) time.Duration {
	if seconds, err := strconv.Atoi(value); err == nil && seconds > 0 {
		return time.Duration(min(seconds, int(maxRetryAfter/time.Second))) * time.Second
	}
	if at, err := http.ParseTime(value); err == nil {
		return max(0, min(at.Sub(now), maxRetryAfter))
	}
	return 0
}
