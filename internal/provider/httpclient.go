package provider

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// RetryPolicy bounds automatic retries for safe, bodyless HTTP requests.
type RetryPolicy struct {
	MaxAttempts int
	BaseDelay   time.Duration
	MaxDelay    time.Duration
}

func DefaultRetryPolicy() RetryPolicy {
	return RetryPolicy{
		MaxAttempts: 3,
		BaseDelay:   200 * time.Millisecond,
		MaxDelay:    2 * time.Second,
	}
}

func (p RetryPolicy) Validate() error {
	if p.MaxAttempts < 1 || p.MaxAttempts > 5 {
		return errors.New("retry max attempts must be between 1 and 5")
	}
	if p.BaseDelay < 0 {
		return errors.New("retry base delay must not be negative")
	}
	if p.MaxDelay < p.BaseDelay {
		return errors.New("retry max delay must be greater than or equal to base delay")
	}
	return nil
}

// HTTPClient performs provider HTTP requests with bounded timeout and retry behavior.
type HTTPClient struct {
	providerID string
	client     *http.Client
	policy     RetryPolicy
	limiter    RequestLimiter
}

func NewHTTPClient(providerID string, client *http.Client, policy RetryPolicy) (*HTTPClient, error) {
	return NewHTTPClientWithLimiter(providerID, client, policy, nil)
}

// NewHTTPClientWithLimiter creates a provider HTTP client with an optional request limiter.
func NewHTTPClientWithLimiter(providerID string, client *http.Client, policy RetryPolicy, limiter RequestLimiter) (*HTTPClient, error) {
	if strings.TrimSpace(providerID) == "" {
		return nil, errors.New("provider id is required")
	}
	if err := policy.Validate(); err != nil {
		return nil, fmt.Errorf("validate retry policy: %w", err)
	}
	if client == nil {
		client = &http.Client{}
	}
	clientCopy := *client
	if clientCopy.Timeout <= 0 {
		clientCopy.Timeout = 10 * time.Second
	}
	return &HTTPClient{providerID: providerID, client: &clientCopy, policy: policy, limiter: limiter}, nil
}

// Do returns non-2xx responses together with a typed ProviderError. The caller
// remains responsible for closing any non-nil response body.
func (c *HTTPClient) Do(req *http.Request) (*http.Response, error) {
	if req == nil {
		return nil, errors.New("HTTP request is required")
	}

	attempts := 1
	if retrySafe(req) {
		attempts = c.policy.MaxAttempts
	}

	for attempt := 1; attempt <= attempts; attempt++ {
		if c.limiter != nil {
			if err := c.limiter.Wait(req.Context()); err != nil {
				return nil, c.requestError(err, false)
			}
		}
		response, err := c.client.Do(req.Clone(req.Context()))
		if err != nil {
			if req.Context().Err() != nil {
				return nil, c.requestError(err, false)
			}
			if attempt < attempts {
				if waitErr := waitForRetry(req.Context(), c.backoff(attempt)); waitErr != nil {
					return nil, c.requestError(waitErr, false)
				}
				continue
			}
			return nil, c.requestError(err, true)
		}

		if !retryableStatus(response.StatusCode) || attempt == attempts {
			if response.StatusCode >= http.StatusBadRequest {
				return response, c.statusError(response)
			}
			return response, nil
		}

		retryAfter := parseRetryAfter(response.Header.Get("Retry-After"), time.Now())
		delay := c.backoff(attempt)
		if retryAfter > delay {
			delay = retryAfter
		}
		if delay > c.policy.MaxDelay {
			delay = c.policy.MaxDelay
		}
		drainAndClose(response.Body)
		if err := waitForRetry(req.Context(), delay); err != nil {
			return nil, c.requestError(err, false)
		}
	}

	return nil, &ProviderError{
		ProviderID: c.providerID,
		Code:       ErrorCodeUnknown,
		Message:    "provider request ended without a response",
	}
}

func retrySafe(req *http.Request) bool {
	if req.Body != nil && req.Body != http.NoBody {
		return false
	}
	switch req.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	default:
		return false
	}
}

func retryableStatus(status int) bool {
	switch status {
	case http.StatusRequestTimeout, http.StatusTooManyRequests,
		http.StatusInternalServerError, http.StatusBadGateway,
		http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	default:
		return false
	}
}

func (c *HTTPClient) backoff(attempt int) time.Duration {
	delay := c.policy.BaseDelay
	for i := 1; i < attempt; i++ {
		if delay >= c.policy.MaxDelay/2 {
			return c.policy.MaxDelay
		}
		delay *= 2
	}
	if delay > c.policy.MaxDelay {
		return c.policy.MaxDelay
	}
	return delay
}

func (c *HTTPClient) requestError(err error, retryable bool) *ProviderError {
	code := ErrorCodeUnavailable
	if errors.Is(err, context.DeadlineExceeded) {
		code = ErrorCodeTimeout
	}
	if errors.Is(err, context.Canceled) {
		retryable = false
	}
	return &ProviderError{
		ProviderID: c.providerID,
		Code:       code,
		Message:    "provider HTTP request failed",
		Retryable:  retryable,
		Cause:      err,
	}
}

func (c *HTTPClient) statusError(response *http.Response) *ProviderError {
	code := ErrorCodeUnknown
	switch response.StatusCode {
	case http.StatusRequestTimeout, http.StatusGatewayTimeout:
		code = ErrorCodeTimeout
	case http.StatusTooManyRequests:
		code = ErrorCodeRateLimited
	case http.StatusUnauthorized, http.StatusForbidden:
		code = ErrorCodeUnauthorized
	case http.StatusNotFound:
		code = ErrorCodeNotFound
	default:
		if response.StatusCode >= http.StatusInternalServerError {
			code = ErrorCodeUnavailable
		}
	}
	retryAfter := parseRetryAfter(response.Header.Get("Retry-After"), time.Now())
	if retryAfter > c.policy.MaxDelay {
		retryAfter = c.policy.MaxDelay
	}
	return &ProviderError{
		ProviderID: c.providerID,
		Code:       code,
		Message:    fmt.Sprintf("provider returned HTTP status %d", response.StatusCode),
		Retryable:  retryableStatus(response.StatusCode),
		RetryAfter: retryAfter,
	}
}

func parseRetryAfter(value string, now time.Time) time.Duration {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	if isRetryAfterDeltaSeconds(value) {
		seconds, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			// A syntactically valid delta-seconds value may exceed int64.
			// Saturate here; callers apply the configured retry-delay bound.
			return time.Duration(1<<63 - 1)
		}
		if seconds <= 0 {
			return 0
		}
		maxSeconds := int64((1<<63 - 1) / int64(time.Second))
		if seconds > maxSeconds {
			return time.Duration(1<<63 - 1)
		}
		return time.Duration(seconds) * time.Second
	}
	when, err := http.ParseTime(value)
	if err != nil || !when.After(now) {
		return 0
	}
	return when.Sub(now)
}

func isRetryAfterDeltaSeconds(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func waitForRetry(ctx context.Context, delay time.Duration) error {
	if delay <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func drainAndClose(body io.ReadCloser) {
	if body == nil {
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(body, 32<<10))
	_ = body.Close()
}
