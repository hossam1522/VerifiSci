package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"
)

var (
	DefaultHTTPClient = &http.Client{
		Timeout: 25 * time.Second,
	}
	DefaultUserAgent = "VerifiSci/1.0 (+https://github.com/hossam1522/VerifiSci)"

	// MaxBodyBytes bounds every response body read.
	MaxBodyBytes int64 = 10 << 20
	// MaxRetryAfter caps how long a 429 Retry-After is honoured; longer waits fail fast.
	MaxRetryAfter = 10 * time.Second
	// RetryBaseDelay is the exponential backoff base (overridable in tests).
	RetryBaseDelay = time.Second
)

// HTTPError is returned for non-2xx responses so callers can tell 404 (not found)
// apart from 429/5xx (lookup failed).
type HTTPError struct {
	StatusCode int
	Status     string
	URL        string

	retryAfter time.Duration // honoured 429 Retry-After; -1 = use backoff
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("HTTP %d (%s) from %s", e.StatusCode, e.Status, e.URL)
}

// IsNotFound reports whether err is an HTTP 404/410 answer.
func IsNotFound(err error) bool {
	var he *HTTPError
	return errors.As(err, &he) && (he.StatusCode == http.StatusNotFound || he.StatusCode == http.StatusGone)
}

func SafeGet(url string, headers map[string]string, maxRetries int) ([]byte, error) {
	return SafeGetContext(context.Background(), url, headers, maxRetries)
}

// SafeGetContext GETs url with up to maxRetries attempts, retrying network errors, 5xx
// and 429 (honouring Retry-After up to MaxRetryAfter). Other 4xx return at once as *HTTPError.
func SafeGetContext(ctx context.Context, url string, headers map[string]string, maxRetries int) ([]byte, error) {
	if maxRetries <= 0 {
		maxRetries = 3
	}

	var lastErr error
	for attempt := 0; attempt < maxRetries; attempt++ {
		if attempt > 0 {
			delay := RetryBaseDelay << (attempt - 1)
			var he *HTTPError
			if errors.As(lastErr, &he) && he.retryAfter >= 0 {
				delay = he.retryAfter
			}
			select {
			case <-ctx.Done():
				return nil, fmt.Errorf("%w (last error: %v)", ctx.Err(), lastErr)
			case <-time.After(delay):
			}
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", DefaultUserAgent)
		req.Header.Set("Accept", "application/json")
		for k, v := range headers {
			req.Header.Set(k, v)
		}

		resp, err := DefaultHTTPClient.Do(req)
		if err != nil {
			lastErr = err
			if ctx.Err() != nil {
				return nil, err
			}
			continue
		}

		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
			resp.Body.Close()
			he := &HTTPError{StatusCode: resp.StatusCode, Status: resp.Status, URL: url, retryAfter: -1}
			lastErr = he
			if resp.StatusCode == http.StatusTooManyRequests {
				if d, ok := parseRetryAfter(resp.Header.Get("Retry-After")); ok {
					if d > MaxRetryAfter {
						return nil, he
					}
					he.retryAfter = d
				}
			}
			continue
		}
		if resp.StatusCode >= 400 {
			resp.Body.Close()
			return nil, &HTTPError{StatusCode: resp.StatusCode, Status: resp.Status, URL: url}
		}

		body, err := io.ReadAll(io.LimitReader(resp.Body, MaxBodyBytes+1))
		resp.Body.Close()
		if err != nil {
			return nil, err
		}
		if int64(len(body)) > MaxBodyBytes {
			return nil, fmt.Errorf("response from %s exceeds %d bytes", url, MaxBodyBytes)
		}
		return body, nil
	}

	return nil, lastErr
}

// parseRetryAfter parses a Retry-After header (delta-seconds or HTTP-date).
func parseRetryAfter(v string) (time.Duration, bool) {
	if v == "" {
		return 0, false
	}
	if s, err := strconv.Atoi(v); err == nil && s >= 0 {
		return time.Duration(s) * time.Second, true
	}
	if t, err := http.ParseTime(v); err == nil {
		return max(time.Until(t), 0), true
	}
	return 0, false
}
