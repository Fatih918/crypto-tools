package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
)

type marketRegimeReportReaderStub struct {
	report experiment.MarketRegimePerformanceReport
	err    error
	calls  int
}

func (s *marketRegimeReportReaderStub) Get(context.Context, string, string) (experiment.MarketRegimePerformanceReport, error) {
	s.calls++
	return s.report, s.err
}

func TestMarketRegimePerformanceReportHandlerRejectsInvalidRequests(t *testing.T) {
	reader := &marketRegimeReportReaderStub{}
	handler := NewMarketRegimePerformanceReportHandler(reader)
	validPath := "/api/v1/backtests/11111111-1111-4111-8111-111111111111/market-regimes/" +
		"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/report"
	cases := []struct {
		name   string
		method string
		path   string
		want   int
	}{
		{name: "invalid run ID", method: http.MethodGet, path: "/api/v1/backtests/not-a-uuid/market-regimes/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/report", want: http.StatusNotFound},
		{name: "invalid fingerprint", method: http.MethodGet, path: "/api/v1/backtests/11111111-1111-4111-8111-111111111111/market-regimes/not-a-fingerprint/report", want: http.StatusNotFound},
		{name: "method not allowed", method: http.MethodPost, path: validPath, want: http.StatusMethodNotAllowed},
		{name: "unexpected query", method: http.MethodGet, path: validPath + "?limit=10", want: http.StatusBadRequest},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, httptest.NewRequest(test.method, test.path, nil))
			if recorder.Code != test.want {
				t.Fatalf("status = %d, want %d", recorder.Code, test.want)
			}
		})
	}
	if reader.calls != 0 {
		t.Fatalf("reader called %d times for invalid requests", reader.calls)
	}
}

func TestMarketRegimePerformanceReportHandlerMapsSourceErrors(t *testing.T) {
	validPath := "/api/v1/backtests/11111111-1111-4111-8111-111111111111/market-regimes/" +
		"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/report"
	for _, test := range []struct {
		name string
		err  error
		want int
	}{
		{name: "missing run", err: database.ErrBacktestRunNotFound, want: http.StatusNotFound},
		{name: "artifact integrity failure", err: database.ErrInvalidMarketRegimeArtifact, want: http.StatusInternalServerError},
		{name: "temporary failure", err: errors.New("database unavailable"), want: http.StatusServiceUnavailable},
	} {
		t.Run(test.name, func(t *testing.T) {
			reader := &marketRegimeReportReaderStub{err: test.err}
			handler := NewMarketRegimePerformanceReportHandler(reader)
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, validPath, nil))
			if recorder.Code != test.want {
				t.Fatalf("status = %d, want %d; body=%s", recorder.Code, test.want, recorder.Body.String())
			}
			if reader.calls != 1 {
				t.Fatalf("reader calls = %d, want 1", reader.calls)
			}
		})
	}
}

func TestMarketRegimePerformanceReportHandlerUnavailable(t *testing.T) {
	handler := NewMarketRegimePerformanceReportHandler(nil)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet,
		"/api/v1/backtests/11111111-1111-4111-8111-111111111111/market-regimes/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/report", nil))
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusServiceUnavailable)
	}
}
