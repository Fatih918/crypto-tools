package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	app "github.com/Fatih918/crypto-tools/internal/application/experiment"
	domain "github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
)

type sensitivityCandidateSubmitterStub struct {
	request app.SensitivityCandidateDispatchRequest
	result  app.SensitivityCandidateDispatch
	err     error
}

func (s *sensitivityCandidateSubmitterStub) Submit(_ context.Context, request app.SensitivityCandidateDispatchRequest) (app.SensitivityCandidateDispatch, error) {
	s.request = request
	return s.result, s.err
}

func TestSensitivityCandidateDispatchHandlerSubmitsOnlyPersistedCandidateReference(t *testing.T) {
	const (
		experimentID = "123e4567-e89b-12d3-a456-426614174000"
		fingerprint  = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		candidateID  = "sensitivity_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	)
	stub := &sensitivityCandidateSubmitterStub{
		result: app.SensitivityCandidateDispatch{
			Manifest: domain.SensitivityCandidateExecutionManifest{
				ExecutionID:      "sensitivity-execution-01",
				Fingerprint:      strings.Repeat("c", 64),
				InputFingerprint: strings.Repeat("d", 64),
			},
			Attempt: 1,
			Job:     jobs.Job{ID: "queue-job-01", Status: "queued"},
			Created: true,
		},
	}
	handler := NewSensitivityCandidateDispatchHandler(stub)
	path := "/api/v1/experiments/" + experimentID + "/parameter-sensitivity/" + fingerprint + "/candidates/" + candidateID + "/dispatch"
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"max_attempts":4}`))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusAccepted {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if stub.request.ExperimentID != experimentID || stub.request.SensitivityFingerprint != fingerprint ||
		stub.request.CandidateID != candidateID || stub.request.MaxAttempts != 4 ||
		stub.request.CreatedAt.IsZero() || stub.request.CreatedAt.Location() != time.UTC {
		t.Fatalf("unexpected application request: %+v", stub.request)
	}
	if strings.Contains(recorder.Body.String(), `"input":`) || !strings.Contains(recorder.Body.String(), "queue-job-01") {
		t.Fatalf("response must expose references, not M13 input: %s", recorder.Body.String())
	}
	if recorder.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatal("dispatch response must not be cached")
	}
}

func TestSensitivityCandidateDispatchHandlerRejectsClientControlledExecutionData(t *testing.T) {
	handler := NewSensitivityCandidateDispatchHandler(&sensitivityCandidateSubmitterStub{})
	path := "/api/v1/experiments/123e4567-e89b-12d3-a456-426614174000/parameter-sensitivity/" +
		strings.Repeat("a", 64) + "/candidates/sensitivity_" + strings.Repeat("b", 32) + "/dispatch"
	for _, body := range []string{
		`{"input":{"range":{}}}`,
		`{"parameters":{"window":3}}`,
		`{"metrics":{"profit":1}}`,
		`{"max_attempts":101}`,
		`{"max_attempts":1} {}`,
	} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)))
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("body %s status=%d, want 400", body, recorder.Code)
		}
	}
}

func TestSensitivityCandidateDispatchHandlerMapsQueueFullAndMissingSource(t *testing.T) {
	const path = "/api/v1/experiments/123e4567-e89b-12d3-a456-426614174000/parameter-sensitivity/" +
		"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/candidates/sensitivity_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb/dispatch"
	for _, tc := range []struct {
		err  error
		want int
	}{
		{err: jobs.ErrQueueFull, want: http.StatusTooManyRequests},
		{err: database.ErrSensitivityPlanNotFound, want: http.StatusNotFound},
		{err: errors.New("database unavailable"), want: http.StatusServiceUnavailable},
	} {
		handler := NewSensitivityCandidateDispatchHandler(&sensitivityCandidateSubmitterStub{err: tc.err})
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{}`)))
		if recorder.Code != tc.want {
			t.Fatalf("error=%v status=%d, want %d body=%s", tc.err, recorder.Code, tc.want, recorder.Body.String())
		}
	}
}

func TestSensitivityCandidateDispatchHandlerRejectsWrongMethodMalformedPathAndQuery(t *testing.T) {
	handler := NewSensitivityCandidateDispatchHandler(&sensitivityCandidateSubmitterStub{})
	base := "/api/v1/experiments/123e4567-e89b-12d3-a456-426614174000/parameter-sensitivity/" +
		strings.Repeat("a", 64) + "/candidates/sensitivity_" + strings.Repeat("b", 32) + "/dispatch"
	cases := []struct {
		method, path string
		want         int
	}{
		{http.MethodGet, base, http.StatusMethodNotAllowed},
		{http.MethodPost, strings.Replace(base, "sensitivity_", "candidate_", 1), http.StatusNotFound},
		{http.MethodPost, base + "?priority=100", http.StatusBadRequest},
	}
	for _, tc := range cases {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(tc.method, tc.path, strings.NewReader(`{}`)))
		if recorder.Code != tc.want {
			t.Fatalf("%s %s status=%d, want %d", tc.method, tc.path, recorder.Code, tc.want)
		}
	}
}
