package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/platform/database"
)

type evidenceReaderStub struct {
	artifact database.TestPartitionEvidenceArtifact
	err      error
	gotID    string
}

func (s *evidenceReaderStub) Get(_ context.Context, executionID string) (database.TestPartitionEvidenceArtifact, error) {
	s.gotID = executionID
	return s.artifact, s.err
}

func TestFinalTestReportHandlerReturnsVerifiedEvidenceManifest(t *testing.T) {
	reader := &evidenceReaderStub{artifact: database.TestPartitionEvidenceArtifact{
		ExperimentID:        "11111111-1111-4111-8111-111111111111",
		ExecutionID:         "2222222222222222222222222222222222222222222222222222222222222222",
		BacktestRunID:       "33333333-3333-4333-8333-333333333333",
		ArtifactFingerprint: strings.Repeat("a", 64),
		InputFingerprint:    strings.Repeat("b", 64),
		ResultFingerprint:   strings.Repeat("c", 64),
		SchemaVersion:       1, SHA256: strings.Repeat("d", 64),
		CreatedAt: time.Date(2026, 12, 26, 8, 0, 0, 0, time.UTC),
		Payload:   []byte(`{"schema_version":1,"metrics":{"profit_factor":1.5}}`),
	}}
	handler := NewFinalTestReportHandler(reader)
	request := httptest.NewRequest(http.MethodGet,
		"/api/v1/experiments/11111111-1111-4111-8111-111111111111/test-partitions/2222222222222222222222222222222222222222222222222222222222222222/report", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	if reader.gotID != "2222222222222222222222222222222222222222222222222222222222222222" {
		t.Fatalf("read execution ID = %q", reader.gotID)
	}
	body := response.Body.String()
	for _, expected := range []string{`"result_fingerprint":"` + strings.Repeat("c", 64), `"evidence_sha256":"` + strings.Repeat("d", 64), `"profit_factor":1.5`} {
		if !strings.Contains(body, expected) {
			t.Fatalf("response missing %q: %s", expected, body)
		}
	}
	if response.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("cache control = %q", response.Header().Get("Cache-Control"))
	}
}

func TestFinalTestReportHandlerHidesCrossExperimentEvidence(t *testing.T) {
	reader := &evidenceReaderStub{artifact: database.TestPartitionEvidenceArtifact{
		ExperimentID: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
		ExecutionID:  "2222222222222222222222222222222222222222222222222222222222222222",
	}}
	handler := NewFinalTestReportHandler(reader)
	request := httptest.NewRequest(http.MethodGet,
		"/api/v1/experiments/11111111-1111-4111-8111-111111111111/test-partitions/2222222222222222222222222222222222222222222222222222222222222222/report", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", response.Code)
	}
}

func TestFinalTestReportHandlerMapsMissingEvidenceAndRejectsInvalidRequests(t *testing.T) {
	validPath := "/api/v1/experiments/11111111-1111-4111-8111-111111111111/test-partitions/2222222222222222222222222222222222222222222222222222222222222222/report"
	tests := []struct {
		name   string
		method string
		path   string
		reader *evidenceReaderStub
		want   int
	}{
		{name: "missing evidence", method: http.MethodGet, path: validPath, reader: &evidenceReaderStub{err: database.ErrTestPartitionEvidenceNotFound}, want: http.StatusNotFound},
		{name: "wrong method", method: http.MethodPost, path: validPath, reader: &evidenceReaderStub{}, want: http.StatusMethodNotAllowed},
		{name: "query rejected", method: http.MethodGet, path: validPath + "?format=csv", reader: &evidenceReaderStub{}, want: http.StatusBadRequest},
		{name: "invalid ID", method: http.MethodGet, path: "/api/v1/experiments/not-an-id/test-partitions/2222222222222222222222222222222222222222222222222222222222222222/report", reader: &evidenceReaderStub{}, want: http.StatusNotFound},
		{name: "storage error", method: http.MethodGet, path: validPath, reader: &evidenceReaderStub{err: errors.New("database unavailable")}, want: http.StatusInternalServerError},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			handler := NewFinalTestReportHandler(test.reader)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest(test.method, test.path, nil))
			if response.Code != test.want {
				t.Fatalf("status = %d, want %d; body=%s", response.Code, test.want, response.Body.String())
			}
		})
	}
}
