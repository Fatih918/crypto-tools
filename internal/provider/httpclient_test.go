package provider

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func testHTTPClient(t *testing.T, server *httptest.Server, policy RetryPolicy) *HTTPClient {
	t.Helper()
	client, err := NewHTTPClient("test-provider", server.Client(), policy)
	if err != nil {
		t.Fatal(err)
	}
	return client
}


type countingLimiter struct {
	calls atomic.Int32
}

func (l *countingLimiter) Wait(context.Context) error {
	l.calls.Add(1)
	return nil
}

func TestHTTPClientUsesLimiterForEveryAttempt(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	limiter := &countingLimiter{}
	client, err := NewHTTPClientWithLimiter("test-provider", server.Client(), RetryPolicy{
		MaxAttempts: 2,
	}, limiter)
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest(http.MethodGet, server.URL, nil)
	response, err := client.Do(req)
	if err != nil {
		t.Fatalf("Do() error = %v", err)
	}
	_ = response.Body.Close()
	if got := limiter.calls.Load(); got != 2 {
		t.Fatalf("limiter calls = %d, want 2", got)
	}
}

func TestRateLimiterAllowsInitialBurstAndThenWaits(t *testing.T) {
	limiter, err := NewRateLimiter("test-provider", 30*time.Millisecond, 2)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := limiter.Wait(ctx); err != nil {
		t.Fatal(err)
	}
	if err := limiter.Wait(ctx); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := limiter.Wait(ctx); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed < 20*time.Millisecond {
		t.Fatalf("third token returned too early after %s", elapsed)
	}
}

func TestRateLimiterHonorsContextCancellation(t *testing.T) {
	limiter, err := NewRateLimiter("test-provider", time.Second, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := limiter.Wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if err := limiter.Wait(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Wait() error = %v, want context deadline exceeded", err)
	}
}

func TestNewRateLimiterRejectsInvalidConfiguration(t *testing.T) {
	for _, tc := range []struct {
		providerID string
		interval   time.Duration
		burst      int
	}{
		{"", time.Second, 1},
		{"provider", 0, 1},
		{"provider", time.Second, 0},
		{"provider", time.Second, maxRateLimitBurst + 1},
	} {
		if _, err := NewRateLimiter(tc.providerID, tc.interval, tc.burst); err == nil {
			t.Fatalf("NewRateLimiter(%q, %s, %d) expected error", tc.providerID, tc.interval, tc.burst)
		}
	}
}

func TestHTTPClientRetriesTemporaryStatus(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			http.Error(w, "temporarily unavailable", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "ok")
	}))
	defer server.Close()

	client := testHTTPClient(t, server, RetryPolicy{MaxAttempts: 3})
	req, _ := http.NewRequest(http.MethodGet, server.URL, nil)
	response, err := client.Do(req)
	if err != nil {
		t.Fatalf("Do() error = %v", err)
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(response.Body)
	if string(body) != "ok" || calls.Load() != 2 {
		t.Fatalf("body = %q, calls = %d", body, calls.Load())
	}
}

func TestHTTPClientReturnsTypedErrorAndFinalResponse(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		http.Error(w, "busy", http.StatusServiceUnavailable)
	}))
	defer server.Close()

	client := testHTTPClient(t, server, RetryPolicy{MaxAttempts: 2})
	req, _ := http.NewRequest(http.MethodGet, server.URL, nil)
	response, err := client.Do(req)
	if response == nil {
		t.Fatal("expected final HTTP response")
	}
	defer response.Body.Close()
	var providerErr *ProviderError
	if !errors.As(err, &providerErr) {
		t.Fatalf("Do() error = %T %v, want ProviderError", err, err)
	}
	if providerErr.Code != ErrorCodeUnavailable || !providerErr.Retryable {
		t.Fatalf("unexpected provider error: %#v", providerErr)
	}
	if calls.Load() != 2 {
		t.Fatalf("calls = %d, want 2", calls.Load())
	}
}

func TestHTTPClientMapsProviderStatusErrors(t *testing.T) {
	tests := []struct {
		status int
		code   ProviderErrorCode
	}{
		{status: http.StatusUnauthorized, code: ErrorCodeUnauthorized},
		{status: http.StatusForbidden, code: ErrorCodeUnauthorized},
		{status: http.StatusNotFound, code: ErrorCodeNotFound},
		{status: http.StatusTooManyRequests, code: ErrorCodeRateLimited},
	}
	for _, tt := range tests {
		t.Run(http.StatusText(tt.status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
			}))
			defer server.Close()
			client := testHTTPClient(t, server, RetryPolicy{MaxAttempts: 1})
			req, _ := http.NewRequest(http.MethodGet, server.URL, nil)
			response, err := client.Do(req)
			if response == nil {
				t.Fatal("expected HTTP response")
			}
			defer response.Body.Close()
			var providerErr *ProviderError
			if !errors.As(err, &providerErr) || providerErr.Code != tt.code {
				t.Fatalf("Do() error = %v, want code %q", err, tt.code)
			}
		})
	}
}

func TestHTTPClientDoesNotRetryClientErrors(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		http.Error(w, "bad request", http.StatusBadRequest)
	}))
	defer server.Close()

	client := testHTTPClient(t, server, RetryPolicy{MaxAttempts: 4})
	req, _ := http.NewRequest(http.MethodGet, server.URL, nil)
	response, err := client.Do(req)
	if response == nil {
		t.Fatal("expected HTTP response")
	}
	defer response.Body.Close()
	if err == nil || calls.Load() != 1 {
		t.Fatalf("err = %v, calls = %d", err, calls.Load())
	}
}

func TestHTTPClientDoesNotRetryNonIdempotentMethods(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	}))
	defer server.Close()

	client := testHTTPClient(t, server, RetryPolicy{MaxAttempts: 4})
	req, _ := http.NewRequest(http.MethodPost, server.URL, strings.NewReader("payload"))
	response, err := client.Do(req)
	if response == nil {
		t.Fatal("expected HTTP response")
	}
	defer response.Body.Close()
	if err == nil || calls.Load() != 1 {
		t.Fatalf("err = %v, calls = %d", err, calls.Load())
	}
}

func TestHTTPClientHonorsContextDuringBackoff(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "busy", http.StatusServiceUnavailable)
	}))
	defer server.Close()

	client := testHTTPClient(t, server, RetryPolicy{
		MaxAttempts: 3,
		BaseDelay:   time.Second,
		MaxDelay:    time.Second,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, server.URL, nil)
	_, err := client.Do(req)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Do() error = %v, want context deadline exceeded", err)
	}
}

func TestHTTPClientBoundsRetryAfter(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.Header().Set("Retry-After", "60")
		http.Error(w, "rate limited", http.StatusTooManyRequests)
	}))
	defer server.Close()

	client := testHTTPClient(t, server, RetryPolicy{
		MaxAttempts: 3,
		BaseDelay:   0,
		MaxDelay:    100 * time.Millisecond,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, server.URL, nil)
	_, err := client.Do(req)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Do() error = %v, want context deadline exceeded", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("calls = %d, want 1", calls.Load())
	}
}

func TestHTTPClientRejectsInvalidConfiguration(t *testing.T) {
	if _, err := NewHTTPClient("", nil, DefaultRetryPolicy()); err == nil {
		t.Fatal("expected empty provider ID to fail")
	}
	if _, err := NewHTTPClient("test-provider", nil, RetryPolicy{MaxAttempts: 6}); err == nil {
		t.Fatal("expected excessive retry attempts to fail")
	}
}

func TestHTTPClientAppliesDefaultTimeoutWithoutMutatingClient(t *testing.T) {
	original := &http.Client{}
	client, err := NewHTTPClient("test-provider", original, DefaultRetryPolicy())
	if err != nil {
		t.Fatal(err)
	}
	if client.client.Timeout != 10*time.Second {
		t.Fatalf("timeout = %v, want 10s", client.client.Timeout)
	}
	if original.Timeout != 0 {
		t.Fatalf("original client timeout mutated to %v", original.Timeout)
	}
}

func TestParseRetryAfter(t *testing.T) {
	now := time.Date(2026, time.December, 1, 12, 0, 0, 0, time.UTC)
	if got := parseRetryAfter("3", now); got != 3*time.Second {
		t.Fatalf("seconds Retry-After = %v", got)
	}
	if got := parseRetryAfter(now.Add(5*time.Second).Format(http.TimeFormat), now); got != 5*time.Second {
		t.Fatalf("date Retry-After = %v", got)
	}
	if got := parseRetryAfter("invalid", now); got != 0 {
		t.Fatalf("invalid Retry-After = %v", got)
	}
	if got := parseRetryAfter("-1", now); got != 0 {
		t.Fatalf("negative Retry-After = %v", got)
	}
	if got := parseRetryAfter("9999999999999999999", now); got != time.Duration(1<<63-1) {
		t.Fatalf("oversized Retry-After = %v, want saturated maximum duration", got)
	}
}
