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
	handler := NewExperimentReportAPI(finalTest, walkForward, schedule, comparison)
	cases := []struct {
		path string
		want int
	}{
		{path: "/api/v1/experiments/11111111-1111-4111-8111-111111111111/test-partitions/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/report", want: http.StatusAccepted},
		{path: "/api/v1/experiments/11111111-1111-4111-8111-111111111111/walk-forward-windows/a/b/report", want: http.StatusCreated},
		{path: "/api/v1/experiments/11111111-1111-4111-8111-111111111111/walk-forward-schedules/a/report", want: http.StatusNoContent},
		{path: "/api/v1/experiments/11111111-1111-4111-8111-111111111111/comparisons/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/report", want: http.StatusOK},
	}
	for _, test := range cases {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, test.path, nil))
		if recorder.Code != test.want {
			t.Fatalf("path %q status = %d, want %d", test.path, recorder.Code, test.want)
		}
	}
}
