package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	app "github.com/Fatih918/crypto-tools/internal/application/backtest"
)

type backtestCancellerFunc func(context.Context, string, time.Time) (app.CancellationResult, error)

func (f backtestCancellerFunc) Cancel(ctx context.Context, runID string, at time.Time) (app.CancellationResult, error) {
	return f(ctx, runID, at)
}

func TestBacktestHandlerCancelsQueuedRunImmediately(t *testing.T) {
	const runID = "54000000-0000-4000-8000-000000000001"
	called := false
	handler := NewBacktestHandler(nil, nil, backtestCancellerFunc(func(_ context.Context, id string, at time.Time) (app.CancellationResult, error) {
		called = true
		if id != runID || at.IsZero() || at.Location() != time.UTC {
			t.Fatalf("unexpected cancellation input: id=%q at=%v", id, at)
		}
		return app.CancellationResult{RunID: id, State: "cancelled"}, nil
	}))

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodDelete, "/api/v1/backtests/"+runID, nil))
	if !called || recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"state":"cancelled"`) {
		t.Fatalf("response = %d %s; called=%v", recorder.Code, recorder.Body.String(), called)
	}
}

func TestBacktestHandlerReturnsAcceptedForRunningCancellation(t *testing.T) {
	const runID = "54000000-0000-4000-8000-000000000001"
	handler := NewBacktestHandler(nil, nil, backtestCancellerFunc(func(_ context.Context, id string, _ time.Time) (app.CancellationResult, error) {
		return app.CancellationResult{RunID: id, State: "cancellation_requested"}, nil
	}))

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodDelete, "/api/v1/backtests/"+runID, nil))
	if recorder.Code != http.StatusAccepted || !strings.Contains(recorder.Body.String(), `"state":"cancellation_requested"`) {
		t.Fatalf("response = %d %s, want 202 cancellation_requested", recorder.Code, recorder.Body.String())
	}
}

func TestBacktestHandlerMapsCancellationErrors(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{name: "missing", err: app.ErrBacktestCancellationNotFound, status: http.StatusNotFound, code: "backtest_run_not_found"},
		{name: "terminal", err: app.ErrBacktestCancellationConflict, status: http.StatusConflict, code: "backtest_run_terminal"},
		{name: "invalid", err: app.ErrInvalidBacktestCancellation, status: http.StatusBadRequest, code: "invalid_backtest_cancellation"},
		{name: "internal", err: errors.New("database unavailable"), status: http.StatusInternalServerError, code: "backtest_cancellation_failed"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			handler := NewBacktestHandler(nil, nil, backtestCancellerFunc(func(context.Context, string, time.Time) (app.CancellationResult, error) {
				return app.CancellationResult{}, test.err
			}))
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodDelete, "/api/v1/backtests/54000000-0000-4000-8000-000000000001", nil))
			if recorder.Code != test.status || !strings.Contains(recorder.Body.String(), test.code) {
				t.Fatalf("response = %d %s, want %d and %q", recorder.Code, recorder.Body.String(), test.status, test.code)
			}
		})
	}
}

func TestBacktestHandlerRejectsInvalidCancellationPathAndUnavailableService(t *testing.T) {
	invalid := NewBacktestHandler(nil, nil, backtestCancellerFunc(func(context.Context, string, time.Time) (app.CancellationResult, error) {
		t.Fatal("cancellation service must not be called for invalid path")
		return app.CancellationResult{}, nil
	}))
	for _, path := range []string{"/api/v1/backtests/not-a-uuid", "/api/v1/backtests/54000000-0000-4000-8000-000000000001/results"} {
		recorder := httptest.NewRecorder()
		invalid.ServeHTTP(recorder, httptest.NewRequest(http.MethodDelete, path, nil))
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("path %q status = %d, want 400", path, recorder.Code)
		}
	}

	unavailable := NewBacktestHandler(nil, nil)
	recorder := httptest.NewRecorder()
	unavailable.ServeHTTP(recorder, httptest.NewRequest(http.MethodDelete, "/api/v1/backtests/54000000-0000-4000-8000-000000000001", nil))
	if recorder.Code != http.StatusServiceUnavailable || !strings.Contains(recorder.Body.String(), "backtest_cancellation_unavailable") {
		t.Fatalf("unavailable response = %d %s", recorder.Code, recorder.Body.String())
	}
}
