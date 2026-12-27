package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Fatih918/crypto-tools/internal/platform/database"
)

type walkForwardEvidenceReaderStub struct {
	artifact database.WalkForwardWindowTestEvidenceArtifact
	err      error
	gotID    string
}

func (s *walkForwardEvidenceReaderStub) Get(_ context.Context, executionID string) (database.WalkForwardWindowTestEvidenceArtifact, error) {
	s.gotID = executionID
	return s.artifact, s.err
}

const (
	walkForwardExperimentID = "11111111-1111-4111-8111-111111111111"
	walkForwardScheduleID   = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	walkForwardExecutionID  = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

func TestWalkForwardWindowReportHandlerReturnsPersistedEvidence(t *testing.T) {
	reader := &walkForwardEvidenceReaderStub{artifact: database.WalkForwardWindowTestEvidenceArtifact{
		ExperimentID: walkForwardExperimentID, ScheduleFingerprint: walkForwardScheduleID,
		ExecutionID: walkForwardExecutionID, WindowID: strings.Repeat("c", 64),
		SelectionFingerprint: strings.Repeat("d", 64), BacktestRunID: "33333333-3333-4333-8333-333333333333",
		InputFingerprint: strings.Repeat("e", 64), ResultFingerprint: strings.Repeat("f", 64),
		SchemaVersion: 1, SHA256: strings.Repeat("1", 64),
		Payload: []byte(`{"schema_version":1,"metrics":{"profit_factor":1.5}}`),
	}}
	handler := NewWalkForwardWindowReportHandler(reader)
	path := "/api/v1/experiments/" + walkForwardExperimentID + "/walk-forward-windows/" +
		walkForwardScheduleID + "/" + walkForwardExecutionID + "/report"
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	if reader.gotID != walkForwardExecutionID {
		t.Fatalf("read execution ID = %q", reader.gotID)
	}
	for _, expected := range []string{
		`"schedule_fingerprint":"` + walkForwardScheduleID,
		`"window_test_execution_id":"` + walkForwardExecutionID,
		`"evidence_sha256":"` + strings.Repeat("1", 64),
		`"profit_factor":1.5`,
	} {
		if !strings.Contains(response.Body.String(), expected) {
			t.Fatalf("response missing %q: %s", expected, response.Body.String())
		}
	}
	if response.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("cache control = %q", response.Header().Get("Cache-Control"))
	}
}

func TestWalkForwardWindowReportHandlerHidesForeignScheduleOrExperiment(t *testing.T) {
	tests := []struct {
		name     string
		artifact database.WalkForwardWindowTestEvidenceArtifact
	}{
		{name: "foreign experiment", artifact: database.WalkForwardWindowTestEvidenceArtifact{
			ExperimentID: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", ScheduleFingerprint: walkForwardScheduleID, ExecutionID: walkForwardExecutionID,
		}},
		{name: "foreign schedule", artifact: database.WalkForwardWindowTestEvidenceArtifact{
			ExperimentID: walkForwardExperimentID, ScheduleFingerprint: strings.Repeat("9", 64), ExecutionID: walkForwardExecutionID,
		}},
	}
	path := "/api/v1/experiments/" + walkForwardExperimentID + "/walk-forward-windows/" +
		walkForwardScheduleID + "/" + walkForwardExecutionID + "/report"
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			NewWalkForwardWindowReportHandler(&walkForwardEvidenceReaderStub{artifact: test.artifact}).ServeHTTP(
				response, httptest.NewRequest(http.MethodGet, path, nil),
			)
			if response.Code != http.StatusNotFound {
				t.Fatalf("status = %d, want 404", response.Code)
			}
		})
	}
}

func TestWalkForwardWindowReportHandlerRejectsInvalidRequests(t *testing.T) {
	path := "/api/v1/experiments/" + walkForwardExperimentID + "/walk-forward-windows/" +
		walkForwardScheduleID + "/" + walkForwardExecutionID + "/report"
	tests := []struct {
		name   string
		method string
		path   string
		reader *walkForwardEvidenceReaderStub
		want   int
	}{
		{name: "missing", method: http.MethodGet, path: path, reader: &walkForwardEvidenceReaderStub{err: database.ErrWalkForwardWindowTestEvidenceNotFound}, want: http.StatusNotFound},
		{name: "wrong method", method: http.MethodPost, path: path, reader: &walkForwardEvidenceReaderStub{}, want: http.StatusMethodNotAllowed},
		{name: "query", method: http.MethodGet, path: path + "?format=xlsx", reader: &walkForwardEvidenceReaderStub{}, want: http.StatusBadRequest},
		{name: "invalid schedule", method: http.MethodGet, path: path[:strings.Index(path, walkForwardScheduleID)] + "not-a-fingerprint" + path[strings.Index(path, walkForwardScheduleID)+64:], reader: &walkForwardEvidenceReaderStub{}, want: http.StatusNotFound},
		{name: "read failure", method: http.MethodGet, path: path, reader: &walkForwardEvidenceReaderStub{err: errors.New("database unavailable")}, want: http.StatusInternalServerError},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			NewWalkForwardWindowReportHandler(test.reader).ServeHTTP(response, httptest.NewRequest(test.method, test.path, nil))
			if response.Code != test.want {
				t.Fatalf("status = %d, want %d; body=%s", response.Code, test.want, response.Body.String())
			}
		})
	}
}
