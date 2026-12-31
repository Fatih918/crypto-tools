package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestBacktestAPIDispatchesMarketRegimeReport(t *testing.T) {
	marketRegimeReport := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	handler := NewBacktestAPI(nil, nil, nil, nil, marketRegimeReport)
	request := httptest.NewRequest(http.MethodGet,
		"/api/v1/backtests/11111111-1111-4111-8111-111111111111/market-regimes/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/report", nil)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("market-regime report status = %d, want %d", recorder.Code, http.StatusOK)
	}
}

func TestBacktestAPIMarketRegimeReportUnavailable(t *testing.T) {
	handler := NewBacktestAPI(nil, nil)
	request := httptest.NewRequest(http.MethodGet,
		"/api/v1/backtests/11111111-1111-4111-8111-111111111111/market-regimes/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/report", nil)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("market-regime report status = %d, want %d", recorder.Code, http.StatusServiceUnavailable)
	}
}
