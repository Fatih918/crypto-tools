package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestExperimentReportAPIDispatchesDedicatedReportHandlers(t *testing.T) {
	finalTest := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusAccepted) })
	walkForward := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusCreated) })
	schedule := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	comparison := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	comparisonXLSX := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusCreated) })
	comparisonAssembly := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusAccepted) })
	validationSubmission := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusCreated) })
	sensitivityDispatch := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusAccepted) })
	marketRegimeReport := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	handler := NewExperimentReportAPI(finalTest, walkForward, schedule, comparison, comparisonXLSX, comparisonAssembly, validationSubmission, sensitivityDispatch, marketRegimeReport)
	cases := []struct {
		path string
		want int
	}{
		{path: "/api/v1/experiments/11111111-1111-4111-8111-111111111111/test-partitions/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/report", want: http.StatusAccepted},
		{path: "/api/v1/experiments/11111111-1111-4111-8111-111111111111/walk-forward-windows/a/b/report", want: http.StatusCreated},
		{path: "/api/v1/experiments/11111111-1111-4111-8111-111111111111/walk-forward-schedules/a/report", want: http.StatusNoContent},
		{path: "/api/v1/experiments/11111111-1111-4111-8111-111111111111/comparisons/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/report", want: http.StatusOK},
		{path: "/api/v1/experiments/11111111-1111-4111-8111-111111111111/comparisons/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/report.xlsx", want: http.StatusCreated},
		{path: "/api/v1/backtests/11111111-1111-4111-8111-111111111111/market-regimes/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/report", want: http.StatusOK},
	}
	for _, test := range cases {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, test.path, nil))
		if recorder.Code != test.want {
			t.Fatalf("path %q status = %d, want %d", test.path, recorder.Code, test.want)
		}
	}
	validationRecorder := httptest.NewRecorder()
	handler.ServeHTTP(validationRecorder, httptest.NewRequest(http.MethodPost, "/api/v1/experiments/11111111-1111-4111-8111-111111111111/validation-protocols", nil))
	if validationRecorder.Code != http.StatusCreated {
		t.Fatalf("validation submission route status = %d, want %d", validationRecorder.Code, http.StatusCreated)
	}
	assemblyRecorder := httptest.NewRecorder()
	handler.ServeHTTP(assemblyRecorder, httptest.NewRequest(http.MethodPost,
		"/api/v1/experiments/11111111-1111-4111-8111-111111111111/comparisons/assemble", nil))
	if assemblyRecorder.Code != http.StatusAccepted {
		t.Fatalf("comparison assembly route status = %d, want %d", assemblyRecorder.Code, http.StatusAccepted)
	}
	sensitivityRecorder := httptest.NewRecorder()
	handler.ServeHTTP(sensitivityRecorder, httptest.NewRequest(http.MethodPost,
		"/api/v1/experiments/11111111-1111-4111-8111-111111111111/parameter-sensitivity/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/candidates/sensitivity_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb/dispatch", nil))
	if sensitivityRecorder.Code != http.StatusAccepted {
		t.Fatalf("sensitivity candidate dispatch route status = %d, want %d", sensitivityRecorder.Code, http.StatusAccepted)
	}
}
