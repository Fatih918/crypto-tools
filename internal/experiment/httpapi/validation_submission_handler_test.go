package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	app "github.com/Fatih918/crypto-tools/internal/application/experiment"
	domain "github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/jobs"
)

type validationSubmissionStub struct {
	protocolRequest   app.ValidationProtocolCreateRequest
	manifestRequest   app.ValidationManifestCreateRequest
	evaluationRequest app.ValidationEvaluationSubmissionRequest
	protocol          domain.ValidationProtocol
	protocolCreated   bool
	manifest          domain.ValidationEvaluationManifest
	manifestCreated   bool
	submission        app.ValidationEvaluationSubmission
	protocolErr       error
	manifestErr       error
	submissionErr     error
}

func (s *validationSubmissionStub) CreateProtocol(_ context.Context, request app.ValidationProtocolCreateRequest) (domain.ValidationProtocol, bool, error) {
	s.protocolRequest = request
	return s.protocol, s.protocolCreated, s.protocolErr
}

func (s *validationSubmissionStub) CreateManifest(_ context.Context, request app.ValidationManifestCreateRequest) (domain.ValidationEvaluationManifest, bool, error) {
	s.manifestRequest = request
	return s.manifest, s.manifestCreated, s.manifestErr
}

func (s *validationSubmissionStub) SubmitEvaluation(_ context.Context, request app.ValidationEvaluationSubmissionRequest) (app.ValidationEvaluationSubmission, error) {
	s.evaluationRequest = request
	return s.submission, s.submissionErr
}

func TestValidationSubmissionHandlerCreatesProtocolWithoutClientM13Input(t *testing.T) {
	stub := &validationSubmissionStub{
		protocol: domain.ValidationProtocol{
			SchemaVersion: 1, Version: domain.ValidationProtocolVersion,
			BaseInputFingerprint: strings.Repeat("a", 64),
			Development:          domain.EvaluationWindow{ID: "development"},
			Validation:           domain.EvaluationWindow{ID: "validation"},
			WalkForward:          []domain.WalkForwardEvaluationWindow{{ID: "wf-01"}},
			FinalTest:            domain.EvaluationWindow{ID: "final_test"},
			Fingerprint:          strings.Repeat("b", 64),
		},
		protocolCreated: true,
	}
	handler := NewValidationSubmissionHandler(stub)
	body := `{"development":{"id":"development","range":{"start":"2026-01-01T00:00:00Z","end":"2026-01-08T00:00:00Z"}},"validation":{"id":"validation","range":{"start":"2026-01-08T00:00:00Z","end":"2026-01-15T00:00:00Z"}},"walk_forward":[{"id":"wf-01","training_range":{"start":"2026-01-15T00:00:00Z","end":"2026-01-17T00:00:00Z"},"validation_range":{"start":"2026-01-17T00:00:00Z","end":"2026-01-18T00:00:00Z"},"test_range":{"start":"2026-01-18T00:00:00Z","end":"2026-01-20T00:00:00Z"}}],"final_test":{"id":"final_test","range":{"start":"2026-01-23T00:00:00Z","end":"2026-01-31T00:00:00Z"}}}`
	request := httptest.NewRequest(http.MethodPost, "/api/v1/experiments/123e4567-e89b-12d3-a456-426614174000/validation-protocols", strings.NewReader(body))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusCreated {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if stub.protocolRequest.ExperimentID != "123e4567-e89b-12d3-a456-426614174000" ||
		stub.protocolRequest.Development.ID != "development" || len(stub.protocolRequest.WalkForward) != 1 {
		t.Fatalf("unexpected protocol application request: %+v", stub.protocolRequest)
	}
	if strings.Contains(recorder.Body.String(), `"base_input":`) {
		t.Fatal("protocol response must not expose or accept a client-supplied M13 input")
	}
	if recorder.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatal("protocol response must not be cached")
	}
}

func TestValidationSubmissionHandlerRejectsClientControlledM13InputAndUnknownFields(t *testing.T) {
	handler := NewValidationSubmissionHandler(&validationSubmissionStub{})
	for _, body := range []string{
		`{"base_input":{"range":{}},"development":{},"validation":{},"walk_forward":[],"final_test":{}}`,
		`{"development":{},"validation":{},"walk_forward":[],"final_test":{},"metrics":{"profit":1}}`,
		`{"development":{},"validation":{},"walk_forward":[],"final_test":{}} {}`,
	} {
		request := httptest.NewRequest(http.MethodPost, "/api/v1/experiments/123e4567-e89b-12d3-a456-426614174000/validation-protocols", strings.NewReader(body))
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("body %s status=%d, want 400", body, recorder.Code)
		}
	}
}

func TestValidationSubmissionHandlerCreatesManifestFromRoleAndWindowOnly(t *testing.T) {
	stub := &validationSubmissionStub{
		manifest: domain.ValidationEvaluationManifest{
			EvaluationID: "evaluation_" + strings.Repeat("e", 64), ProtocolFingerprint: strings.Repeat("a", 64),
			Fingerprint: strings.Repeat("b", 64), InputFingerprint: strings.Repeat("c", 64),
			ParameterFingerprint: strings.Repeat("d", 64), Role: domain.ValidationRoleWalkForwardTest, WindowID: "wf-01",
		},
		manifestCreated: true,
	}
	handler := NewValidationSubmissionHandler(stub)
	path := "/api/v1/experiments/123e4567-e89b-12d3-a456-426614174000/validation-protocols/" + strings.Repeat("a", 64) + "/manifests"
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"role":"walk_forward_test","window_id":"wf-01"}`))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusCreated {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if stub.manifestRequest.Role != domain.ValidationRoleWalkForwardTest || stub.manifestRequest.WindowID != "wf-01" {
		t.Fatalf("unexpected manifest derivation request: %+v", stub.manifestRequest)
	}
	if strings.Contains(recorder.Body.String(), `"input":`) || !strings.Contains(recorder.Body.String(), "evaluation_"+strings.Repeat("e", 64)) {
		t.Fatalf("manifest response must expose fingerprints and identity, not M13 input: %s", recorder.Body.String())
	}
}

func TestValidationSubmissionHandlerRejectsManifestInputOverride(t *testing.T) {
	handler := NewValidationSubmissionHandler(&validationSubmissionStub{})
	path := "/api/v1/experiments/123e4567-e89b-12d3-a456-426614174000/validation-protocols/" + strings.Repeat("a", 64) + "/manifests"
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"role":"walk_forward_test","window_id":"wf-01","input":{"range":{}}}`))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status=%d, want 400", recorder.Code)
	}
}

func TestValidationSubmissionHandlerSubmitsPersistedEvaluationReference(t *testing.T) {
	stub := &validationSubmissionStub{
		submission: app.ValidationEvaluationSubmission{
			Manifest: domain.ValidationEvaluationManifest{
				EvaluationID: "evaluation_" + strings.Repeat("e", 64), ProtocolFingerprint: strings.Repeat("a", 64),
				Fingerprint: strings.Repeat("b", 64), InputFingerprint: strings.Repeat("c", 64),
				ParameterFingerprint: strings.Repeat("d", 64), Role: domain.ValidationRoleWalkForwardTest, WindowID: "wf-01",
			},
			Dispatch: app.ValidationEvaluationDispatch{
				Job:     jobs.Job{ID: "queue-job-id", Status: "queued"},
				Attempt: domain.ValidationEvaluationAttempt{AttemptNumber: 1},
			},
			Created: true,
		},
	}
	handler := NewValidationSubmissionHandler(stub)
	path := "/api/v1/experiments/123e4567-e89b-12d3-a456-426614174000/validation-protocols/" + strings.Repeat("a", 64) + "/evaluations"
	evaluationID := "evaluation_" + strings.Repeat("e", 64)
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"evaluation_id":"`+evaluationID+`","max_attempts":4}`))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusAccepted {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if stub.evaluationRequest.EvaluationID != evaluationID || stub.evaluationRequest.ProtocolFingerprint != strings.Repeat("a", 64) ||
		stub.evaluationRequest.MaxAttempts != 4 {
		t.Fatalf("unexpected evaluation request: %+v", stub.evaluationRequest)
	}
	if strings.Contains(recorder.Body.String(), `"input":`) || !strings.Contains(recorder.Body.String(), "queue-job-id") {
		t.Fatalf("response must expose references, not M13 input: %s", recorder.Body.String())
	}
}

func TestValidationSubmissionHandlerMapsQueueFullAndRejectsQuery(t *testing.T) {
	stub := &validationSubmissionStub{submissionErr: jobs.ErrQueueFull}
	handler := NewValidationSubmissionHandler(stub)
	path := "/api/v1/experiments/123e4567-e89b-12d3-a456-426614174000/validation-protocols/" + strings.Repeat("a", 64) + "/evaluations"
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"evaluation_id":"`+"evaluation_"+strings.Repeat("e", 64)+`"}`))
	request.URL.RawQuery = "override=true"
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("unexpected query status=%d", recorder.Code)
	}

	request = httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"evaluation_id":"`+"evaluation_"+strings.Repeat("e", 64)+`"}`))
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusTooManyRequests {
		t.Fatalf("queue full status=%d, want 429", recorder.Code)
	}
}

func TestValidationSubmissionHandlerRejectsWrongMethodAndMalformedIdentity(t *testing.T) {
	handler := NewValidationSubmissionHandler(&validationSubmissionStub{})
	cases := []struct {
		method, path string
		want         int
	}{
		{http.MethodGet, "/api/v1/experiments/123e4567-e89b-12d3-a456-426614174000/validation-protocols", http.StatusMethodNotAllowed},
		{http.MethodPost, "/api/v1/experiments/not-a-uuid/validation-protocols", http.StatusNotFound},
		{http.MethodPost, "/api/v1/experiments/123e4567-e89b-12d3-a456-426614174000/validation-protocols/bad/manifests", http.StatusNotFound},
		{http.MethodPost, "/api/v1/experiments/123e4567-e89b-12d3-a456-426614174000/validation-protocols/bad/evaluations", http.StatusNotFound},
	}
	for _, tc := range cases {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(tc.method, tc.path, strings.NewReader(`{}`)))
		if recorder.Code != tc.want {
			t.Fatalf("%s %s status=%d, want %d", tc.method, tc.path, recorder.Code, tc.want)
		}
	}
}

func TestValidationSubmissionHandlerMapsServiceUnavailable(t *testing.T) {
	stub := &validationSubmissionStub{submissionErr: errors.New("database unavailable")}
	handler := NewValidationSubmissionHandler(stub)
	path := "/api/v1/experiments/123e4567-e89b-12d3-a456-426614174000/validation-protocols/" + strings.Repeat("a", 64) + "/evaluations"
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"evaluation_id":"`+"evaluation_"+strings.Repeat("e", 64)+`"}`)))
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status=%d, want 503", recorder.Code)
	}
}

func TestValidationSubmissionHandlerMapsTerminalEvaluationConflict(t *testing.T) {
	stub := &validationSubmissionStub{submissionErr: app.ErrValidationEvaluationAlreadyDone}
	handler := NewValidationSubmissionHandler(stub)
	path := "/api/v1/experiments/123e4567-e89b-12d3-a456-426614174000/validation-protocols/" + strings.Repeat("a", 64) + "/evaluations"
	evaluationID := "evaluation_" + strings.Repeat("e", 64)
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"evaluation_id":"`+evaluationID+`"}`))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusConflict {
		t.Fatalf("terminal evaluation status=%d, want 409", recorder.Code)
	}
}
