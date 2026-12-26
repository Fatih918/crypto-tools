package httpserver

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func testHandler(checks ...ReadinessCheck) http.Handler {
	return New("127.0.0.1:0", slog.New(slog.NewTextHandler(io.Discard, nil)), checks...).httpServer.Handler
}

func TestHealthEndpoints(t *testing.T) {
	handler := testHandler()
	for _, path := range []string{"/healthz", "/readyz"} {
		t.Run(path, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
			}
			if !strings.Contains(rec.Body.String(), "status") {
				t.Fatalf("unexpected body: %s", rec.Body.String())
			}
			if rec.Header().Get("X-Request-ID") == "" {
				t.Fatal("missing X-Request-ID")
			}
		})
	}
}

func TestReadinessFailsWhenDependencyFails(t *testing.T) {
	handler := testHandler(func(_ context.Context) error {
		return errors.New("database unavailable")
	})
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
	if !strings.Contains(rec.Body.String(), "not_ready") {
		t.Fatalf("unexpected body: %s", rec.Body.String())
	}
}

func TestRequestIDPreserved(t *testing.T) {
	handler := testHandler()
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	req.Header.Set("X-Request-ID", "trace-123")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if got := rec.Header().Get("X-Request-ID"); got != "trace-123" {
		t.Fatalf("request ID = %q", got)
	}
}

func TestUnknownRouteIsNotFound(t *testing.T) {
	rec := httptest.NewRecorder()
	testHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/missing", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestHTTPMetricsExposeBoundedLabels(t *testing.T) {
	handler := testHandler()
	for _, path := range []string{"/healthz", "/missing"} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	body := rec.Body.String()
	for _, expected := range []string{
		`cip_http_requests_total{method="GET",route="health",status_class="2xx"} 1`,
		`cip_http_requests_total{method="GET",route="other",status_class="4xx"} 1`,
		"cip_http_request_duration_seconds_bucket",
		`le="+Inf"`,
	} {
		if !strings.Contains(body, expected) {
			t.Fatalf("metrics output missing %q: %s", expected, body)
		}
	}
	if strings.Contains(body, "/missing") {
		t.Fatalf("metrics must not expose raw request paths: %s", body)
	}
}

func TestMarketScannerRouteIsRegistered(t *testing.T) {
	scanner := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	})
	handler := NewWithScanner("127.0.0.1:0", slog.New(slog.NewTextHandler(io.Discard, nil)), nil, scanner).httpServer.Handler
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/market/scanner", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
}

func TestRiskAssessmentRoutesAreRegistered(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	})
	server := NewWithHandlers("127.0.0.1:0", slog.New(slog.NewTextHandler(io.Discard, nil)), nil, nil, handler)
	for _, path := range []string{
		"/api/v1/intelligence/risk-assessments",
		"/api/v1/intelligence/risk-assessments/54000000-0000-4000-8000-000000000001",
	} {
		rec := httptest.NewRecorder()
		server.httpServer.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusAccepted {
			t.Fatalf("route %q status = %d, want %d", path, rec.Code, http.StatusAccepted)
		}
	}
}

func TestBacktestRoutesAreRegistered(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	})
	server := NewWithBacktestHandler("127.0.0.1:0", slog.New(slog.NewTextHandler(io.Discard, nil)), nil, nil, nil, handler)
	for _, test := range []struct {
		method string
		path   string
	}{
		{method: http.MethodPost, path: "/api/v1/backtests"},
		{method: http.MethodGet, path: "/api/v1/backtests/54000000-0000-4000-8000-000000000001"},
	} {
		recorder := httptest.NewRecorder()
		server.httpServer.Handler.ServeHTTP(recorder, httptest.NewRequest(test.method, test.path, nil))
		if recorder.Code != http.StatusAccepted {
			t.Fatalf("%s %s status = %d, want 202", test.method, test.path, recorder.Code)
		}
	}
}

func TestBacktestHTTPMetricsUseBoundedRouteLabel(t *testing.T) {
	handler := NewWithBacktestHandler("127.0.0.1:0", slog.New(slog.NewTextHandler(io.Discard, nil)), nil, nil, nil, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	})).httpServer.Handler
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/v1/backtests", nil))
	metrics := httptest.NewRecorder()
	handler.ServeHTTP(metrics, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if !strings.Contains(metrics.Body.String(), `route="backtests"`) {
		t.Fatalf("metrics do not include bounded backtests route label: %s", metrics.Body.String())
	}
	if strings.Contains(metrics.Body.String(), "/api/v1/backtests/") {
		t.Fatalf("metrics must not expose raw run IDs: %s", metrics.Body.String())
	}
}

func TestFinalTestReportRouteIsRegistered(t *testing.T) {
	report := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	server := NewWithBacktestHandler(
		"127.0.0.1:0",
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		nil, nil, nil, nil, report,
	)
	path := "/api/v1/experiments/11111111-1111-4111-8111-111111111111/test-partitions/" + strings.Repeat("a", 64) + "/report"
	recorder := httptest.NewRecorder()
	server.httpServer.Handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("final-test report route status = %d, want 200", recorder.Code)
	}
}
