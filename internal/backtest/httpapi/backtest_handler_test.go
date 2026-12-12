package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	app "github.com/Fatih918/crypto-tools/internal/application/backtest"
	domain "github.com/Fatih918/crypto-tools/internal/backtest"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
)

type submitterFunc func(context.Context, app.SubmissionRequest) (app.Submission, error)

func (f submitterFunc) Submit(ctx context.Context, request app.SubmissionRequest) (app.Submission, error) {
	return f(ctx, request)
}

type runReaderFunc func(context.Context, string) (domain.BacktestRunManifest, error)

func (f runReaderFunc) Get(ctx context.Context, id string) (domain.BacktestRunManifest, error) {
	return f(ctx, id)
}

func TestBacktestHandlerSubmitsValidatedManifest(t *testing.T) {
	input := validHTTPBacktestInput()
	runID := "54000000-0000-4000-8000-000000000001"
	var received app.SubmissionRequest
	handler := NewBacktestHandler(submitterFunc(func(_ context.Context, request app.SubmissionRequest) (app.Submission, error) {
		received = request
		return app.Submission{RunID: runID, JobID: "job-1", Status: domain.BacktestRunQueued, JobState: "queued"}, nil
	}), nil)

	body, err := json.Marshal(submitBacktestRequest{RunID: runID, Input: input})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/v1/backtests", strings.NewReader(string(body)))
	request.Header.Set("Content-Type", "application/json; charset=utf-8")
	request.Header.Set("X-Request-ID", "request-123")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusAccepted {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if recorder.Header().Get("Location") != "/api/v1/backtests/"+runID {
		t.Fatalf("Location = %q", recorder.Header().Get("Location"))
	}
	if received.CorrelationID != runID || received.Manifest.RunID != runID {
		t.Fatalf("unexpected submission request: %+v", received)
	}
	if received.Manifest.Status != domain.BacktestRunQueued || received.Manifest.StartedAt != nil || received.Manifest.FinishedAt != nil {
		t.Fatalf("unexpected initial lifecycle: %+v", received.Manifest)
	}
	if received.Manifest.InputFingerprint == "" || received.Manifest.InputFingerprint != mustHTTPFingerprint(t, input) {
		t.Fatalf("unexpected input fingerprint: %q", received.Manifest.InputFingerprint)
	}
	var response submitBacktestResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Data.JobID != "job-1" || response.Data.Status != domain.BacktestRunQueued {
		t.Fatalf("unexpected response: %+v", response)
	}
}

func TestBacktestHandlerRejectsUnsupportedEngineVersion(t *testing.T) {
	called := false
	handler := NewBacktestHandler(submitterFunc(func(context.Context, app.SubmissionRequest) (app.Submission, error) {
		called = true
		return app.Submission{}, nil
	}), nil)
	input := validHTTPBacktestInput()
	input.EngineVersion = "cip-backtest-engine-v999"
	body, err := json.Marshal(submitBacktestRequest{
		RunID: "54000000-0000-4000-8000-000000000001",
		Input: input,
	})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/v1/backtests", strings.NewReader(string(body)))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), "unsupported_backtest_engine_version") {
		t.Fatalf("response = %d %s, want unsupported engine 400", recorder.Code, recorder.Body.String())
	}
	if called {
		t.Fatal("submission service must not be called for unsupported engine version")
	}
}

func TestBacktestHandlerRejectsMalformedSubmission(t *testing.T) {
	called := false
	handler := NewBacktestHandler(submitterFunc(func(context.Context, app.SubmissionRequest) (app.Submission, error) {
		called = true
		return app.Submission{}, nil
	}), nil)
	tests := []struct {
		name        string
		contentType string
		body        string
		wantStatus  int
	}{
		{name: "wrong content type", contentType: "text/plain", body: "{}", wantStatus: http.StatusUnsupportedMediaType},
		{name: "invalid JSON", contentType: "application/json", body: "{", wantStatus: http.StatusBadRequest},
		{name: "unknown field", contentType: "application/json", body: `{"run_id":"54000000-0000-4000-8000-000000000001","input":{},"unexpected":true}`, wantStatus: http.StatusBadRequest},
		{name: "non canonical run ID", contentType: "application/json", body: `{"run_id":"not-a-uuid","input":{}}`, wantStatus: http.StatusBadRequest},
		{name: "invalid input", contentType: "application/json", body: `{"run_id":"54000000-0000-4000-8000-000000000001","input":{}}`, wantStatus: http.StatusBadRequest},
		{name: "multiple JSON values", contentType: "application/json", body: `{"run_id":"54000000-0000-4000-8000-000000000001","input":{}} {}`, wantStatus: http.StatusBadRequest},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/api/v1/backtests", strings.NewReader(test.body))
			request.Header.Set("Content-Type", test.contentType)
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)
			if recorder.Code != test.wantStatus {
				t.Fatalf("status = %d, want %d; body=%s", recorder.Code, test.wantStatus, recorder.Body.String())
			}
		})
	}
	if called {
		t.Fatal("submission service must not be called for malformed requests")
	}
}

func TestBacktestHandlerRejectsOversizedSubmission(t *testing.T) {
	handler := NewBacktestHandler(submitterFunc(func(context.Context, app.SubmissionRequest) (app.Submission, error) {
		t.Fatal("submission service must not be called")
		return app.Submission{}, nil
	}), nil)
	request := httptest.NewRequest(http.MethodPost, "/api/v1/backtests", strings.NewReader(strings.Repeat(" ", maxBacktestSubmissionBytes+1)))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413", recorder.Code)
	}
}

func TestBacktestHandlerMapsSubmissionErrors(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{name: "duplicate run", err: database.ErrBacktestRunConflict, wantStatus: http.StatusConflict, wantCode: "backtest_run_already_exists"},
		{name: "queue full", err: jobs.ErrQueueFull, wantStatus: http.StatusServiceUnavailable, wantCode: "backtest_queue_full"},
		{name: "invalid submission", err: app.ErrInvalidSubmission, wantStatus: http.StatusBadRequest, wantCode: "invalid_backtest_submission"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			handler := NewBacktestHandler(submitterFunc(func(context.Context, app.SubmissionRequest) (app.Submission, error) {
				return app.Submission{}, test.err
			}), nil)
			body, _ := json.Marshal(submitBacktestRequest{RunID: "54000000-0000-4000-8000-000000000001", Input: validHTTPBacktestInput()})
			request := httptest.NewRequest(http.MethodPost, "/api/v1/backtests", strings.NewReader(string(body)))
			request.Header.Set("Content-Type", "application/json")
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)
			if recorder.Code != test.wantStatus || !strings.Contains(recorder.Body.String(), test.wantCode) {
				t.Fatalf("response = %d %s, want %d and %q", recorder.Code, recorder.Body.String(), test.wantStatus, test.wantCode)
			}
		})
	}
}

func TestBacktestHandlerReadsRunManifest(t *testing.T) {
	runID := "54000000-0000-4000-8000-000000000001"
	manifest := validHTTPManifest(t, runID)
	handler := NewBacktestHandler(nil, runReaderFunc(func(_ context.Context, id string) (domain.BacktestRunManifest, error) {
		if id != runID {
			t.Fatalf("run ID = %q", id)
		}
		return manifest, nil
	}))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/backtests/"+runID, nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var response backtestRunResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Data.RunID != runID || response.Data.Status != domain.BacktestRunQueued {
		t.Fatalf("unexpected manifest response: %+v", response.Data)
	}
}

func TestBacktestHandlerMapsRunReadErrors(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{name: "missing", err: database.ErrBacktestRunNotFound, wantStatus: http.StatusNotFound, wantCode: "backtest_run_not_found"},
		{name: "database failure", err: errors.New("database unavailable"), wantStatus: http.StatusInternalServerError, wantCode: "backtest_run_read_failed"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			handler := NewBacktestHandler(nil, runReaderFunc(func(context.Context, string) (domain.BacktestRunManifest, error) {
				return domain.BacktestRunManifest{}, test.err
			}))
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/backtests/54000000-0000-4000-8000-000000000001", nil))
			if recorder.Code != test.wantStatus || !strings.Contains(recorder.Body.String(), test.wantCode) {
				t.Fatalf("response = %d %s, want %d and %q", recorder.Code, recorder.Body.String(), test.wantStatus, test.wantCode)
			}
		})
	}
}

func TestBacktestHandlerRejectsInvalidRunPath(t *testing.T) {
	handler := NewBacktestHandler(nil, runReaderFunc(func(context.Context, string) (domain.BacktestRunManifest, error) {
		t.Fatal("reader must not be called for invalid ID")
		return domain.BacktestRunManifest{}, nil
	}))
	for _, path := range []string{"/api/v1/backtests/not-a-uuid", "/api/v1/backtests/54000000-0000-4000-8000-000000000001/result"} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("path %q status = %d, want 400", path, recorder.Code)
		}
	}
}

func validHTTPBacktestInput() domain.BacktestReproducibilityInput {
	return domain.BacktestReproducibilityInput{
		Strategy: domain.StrategyConfiguration{
			Identity:   domain.StrategyIdentity{ID: "test-strategy", Version: 1},
			Parameters: []byte(`{"lookback":14}`),
		},
		Dataset: domain.DatasetIdentity{
			ID: "test-dataset", Fingerprint: strings.Repeat("a", 64), ProviderID: "binance_spot",
		},
		Scopes: []domain.InstrumentScope{{
			InstrumentID: "test-instrument", VenueID: "binance_spot", MarketType: "spot", Timeframe: "1h",
		}},
		Range: domain.EvaluationRange{
			Start: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
			End:   time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC),
		},
		UniversePolicy: "fixed-universe-v1",
		Execution:      domain.DefaultExecutionPolicy(),
		Portfolio: domain.PortfolioConfig{
			QuoteCurrency:    "USDT",
			InitialCash:      "10000",
			MaxOpenPositions: 1,
			Sizing: domain.PositionSizingPolicy{
				Method:          "fixed_risk",
				RiskBudgetBPS:   100,
				MaxNotionalBPS:  5000,
				QuantityStep:    "0.001",
				MinimumQuantity: "0.001",
			},
		},
		TradingCosts:  domain.DefaultTradingCostPolicy(),
		CarryCosts:    domain.DefaultCarryCostPolicy(),
		EngineVersion: domain.BacktestEngineVersionV1,
		Performance:   domain.DefaultPerformancePolicy(),
	}
}

func mustHTTPFingerprint(t *testing.T, input domain.BacktestReproducibilityInput) string {
	t.Helper()
	fingerprint, err := domain.FingerprintBacktestInput(input)
	if err != nil {
		t.Fatal(err)
	}
	return fingerprint
}

func validHTTPManifest(t *testing.T, runID string) domain.BacktestRunManifest {
	t.Helper()
	input := validHTTPBacktestInput()
	fingerprint := mustHTTPFingerprint(t, input)
	return domain.BacktestRunManifest{
		SchemaVersion:    domain.BacktestRunManifestSchemaVersion,
		RunID:            runID,
		Input:            input,
		InputFingerprint: fingerprint,
		Status:           domain.BacktestRunQueued,
		CreatedAt:        time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
		Warnings:         []string{},
		MissingData:      []domain.BacktestMissingData{},
	}
}
