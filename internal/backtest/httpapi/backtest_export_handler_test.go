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

	exportapp "github.com/Fatih918/crypto-tools/internal/application/export"
	exportdomain "github.com/Fatih918/crypto-tools/internal/backtest/export"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
)

const (
	exportHandlerRunID = "85000000-0000-4000-8000-000000000001"
	exportHandlerID    = "95000000-0000-4000-8000-000000000001"
)

type exportSubmitterStub struct {
	submission exportapp.Submission
	err        error
	request    exportapp.SubmissionRequest
	calls      int
}

func (s *exportSubmitterStub) Submit(_ context.Context, request exportapp.SubmissionRequest) (exportapp.Submission, error) {
	s.request = request
	s.calls++
	return s.submission, s.err
}

type exportMetadataReaderStub struct {
	metadata exportdomain.Metadata
	err      error
}

func (s exportMetadataReaderStub) Get(context.Context, string) (exportdomain.Metadata, error) {
	return s.metadata, s.err
}

func queuedExportMetadata() exportdomain.Metadata {
	created := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	return exportdomain.Metadata{
		ExportID: exportHandlerID, RunID: exportHandlerRunID,
		ExportSchemaVersion: exportapp.XLSXExportSchemaVersion,
		Status:              exportdomain.StatusQueued, CreatedAt: created, UpdatedAt: created,
	}
}

func availableExportForHandler() exportdomain.Metadata {
	metadata := queuedExportMetadata()
	available := metadata.CreatedAt.Add(time.Minute)
	metadata.Status = exportdomain.StatusAvailable
	metadata.StorageKey = "opaque-private-storage-key"
	metadata.ArtifactSHA256 = strings.Repeat("b", 64)
	metadata.ArtifactBytes = 1024
	metadata.AvailableAt = &available
	metadata.UpdatedAt = available
	return metadata
}

func TestBacktestExportHandlerSubmitsAsyncAndReturnsResourceLocation(t *testing.T) {
	metadata := queuedExportMetadata()
	submitter := &exportSubmitterStub{submission: exportapp.Submission{Export: metadata, Created: true}}
	handler := NewBacktestExportHandler(submitter, exportMetadataReaderStub{})
	request := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/backtests/"+exportHandlerRunID+"/exports",
		strings.NewReader(`{"export_schema_version":1}`),
	)
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	if response.Code != http.StatusAccepted {
		t.Fatalf("status = %d, body=%s", response.Code, response.Body.String())
	}
	wantLocation := "/api/v1/backtests/" + exportHandlerRunID + "/exports/" + exportHandlerID
	if response.Header().Get("Location") != wantLocation || response.Header().Get("Retry-After") != "2" {
		t.Fatalf("unexpected response headers: %v", response.Header())
	}
	if submitter.calls != 1 || submitter.request.RunID != exportHandlerRunID ||
		submitter.request.ExportSchemaVersion != exportapp.XLSXExportSchemaVersion ||
		submitter.request.CorrelationID != exportHandlerRunID || submitter.request.MaxAttempts != 0 {
		t.Fatalf("unexpected submission request: %+v", submitter.request)
	}
	var body backtestExportResponse
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Data.ExportID != exportHandlerID || body.Data.Status != exportdomain.StatusQueued ||
		body.DownloadURL != "" || strings.Contains(response.Body.String(), "storage_key") {
		t.Fatalf("unexpected export response: %+v body=%s", body, response.Body.String())
	}
}

func TestBacktestExportHandlerReturnsExistingAvailableResource(t *testing.T) {
	metadata := availableExportForHandler()
	submitter := &exportSubmitterStub{submission: exportapp.Submission{Export: metadata, Created: false}}
	handler := NewBacktestExportHandler(submitter, exportMetadataReaderStub{})
	request := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/backtests/"+exportHandlerRunID+"/exports",
		strings.NewReader(`{"export_schema_version":1}`),
	)
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", response.Code, response.Body.String())
	}
	wantDownload := "/api/v1/backtests/" + exportHandlerRunID + "/exports/" + exportHandlerID + "/download"
	if response.Header().Get("Location") != strings.TrimSuffix(wantDownload, "/download") {
		t.Fatalf("unexpected Location: %q", response.Header().Get("Location"))
	}
	if !strings.Contains(response.Body.String(), wantDownload) || strings.Contains(response.Body.String(), "storage_key") {
		t.Fatalf("unexpected available export response: %s", response.Body.String())
	}
}

func TestBacktestExportHandlerValidatesSubmissionPayload(t *testing.T) {
	submitter := &exportSubmitterStub{submission: exportapp.Submission{Export: queuedExportMetadata()}}
	handler := NewBacktestExportHandler(submitter, exportMetadataReaderStub{})
	tests := []struct {
		name        string
		path        string
		contentType string
		body        string
		want        int
	}{
		{name: "unsupported schema", path: "/api/v1/backtests/" + exportHandlerRunID + "/exports", contentType: "application/json", body: `{"export_schema_version":2}`, want: http.StatusBadRequest},
		{name: "unknown field", path: "/api/v1/backtests/" + exportHandlerRunID + "/exports", contentType: "application/json", body: `{"export_schema_version":1,"unexpected":"value"}`, want: http.StatusBadRequest},
		{name: "wrong content type", path: "/api/v1/backtests/" + exportHandlerRunID + "/exports", contentType: "text/plain", body: `{"export_schema_version":1}`, want: http.StatusUnsupportedMediaType},
		{name: "invalid run ID", path: "/api/v1/backtests/not-a-uuid/exports", contentType: "application/json", body: `{"export_schema_version":1}`, want: http.StatusNotFound},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, test.path, strings.NewReader(test.body))
			request.Header.Set("Content-Type", test.contentType)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != test.want {
				t.Fatalf("status = %d, want %d, body=%s", response.Code, test.want, response.Body.String())
			}
		})
	}
	if submitter.calls != 0 {
		t.Fatalf("invalid requests reached submission service %d times", submitter.calls)
	}
}

func TestBacktestExportHandlerMapsSubmissionFailures(t *testing.T) {
	for _, test := range []struct {
		name string
		err  error
		want int
	}{
		{name: "source result unavailable", err: database.ErrBacktestExportRunUnavailable, want: http.StatusConflict},
		{name: "queue full", err: jobs.ErrQueueFull, want: http.StatusServiceUnavailable},
		{name: "invalid request", err: exportapp.ErrInvalidSubmission, want: http.StatusBadRequest},
	} {
		t.Run(test.name, func(t *testing.T) {
			submitter := &exportSubmitterStub{err: test.err}
			handler := NewBacktestExportHandler(submitter, exportMetadataReaderStub{})
			request := httptest.NewRequest(
				http.MethodPost,
				"/api/v1/backtests/"+exportHandlerRunID+"/exports",
				strings.NewReader(`{"export_schema_version":1}`),
			)
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != test.want {
				t.Fatalf("status = %d, want %d, body=%s", response.Code, test.want, response.Body.String())
			}
		})
	}
}

func TestBacktestExportHandlerReadsStatusWithoutStorageDetails(t *testing.T) {
	metadata := availableExportForHandler()
	handler := NewBacktestExportHandler(nil, exportMetadataReaderStub{metadata: metadata})
	request := httptest.NewRequest(
		http.MethodGet,
		"/api/v1/backtests/"+exportHandlerRunID+"/exports/"+exportHandlerID,
		nil,
	)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", response.Code, response.Body.String())
	}
	wantDownload := "/api/v1/backtests/" + exportHandlerRunID + "/exports/" + exportHandlerID + "/download"
	if !strings.Contains(response.Body.String(), wantDownload) || strings.Contains(response.Body.String(), "storage_key") ||
		strings.Contains(response.Body.String(), "opaque-private-storage-key") {
		t.Fatalf("status response exposed private storage data or omitted download URL: %s", response.Body.String())
	}
}

func TestBacktestExportHandlerHidesUnknownAndMismatchedExports(t *testing.T) {
	for _, test := range []struct {
		name     string
		metadata exportdomain.Metadata
		err      error
		want     int
	}{
		{name: "unknown", err: database.ErrBacktestExportNotFound, want: http.StatusNotFound},
		{name: "different run", metadata: func() exportdomain.Metadata {
			m := queuedExportMetadata()
			m.RunID = "75000000-0000-4000-8000-000000000001"
			return m
		}(), want: http.StatusNotFound},
	} {
		t.Run(test.name, func(t *testing.T) {
			handler := NewBacktestExportHandler(nil, exportMetadataReaderStub{metadata: test.metadata, err: test.err})
			request := httptest.NewRequest(
				http.MethodGet,
				"/api/v1/backtests/"+exportHandlerRunID+"/exports/"+exportHandlerID,
				nil,
			)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != test.want {
				t.Fatalf("status = %d, want %d", response.Code, test.want)
			}
		})
	}
}

func TestBacktestExportAPIDispatchesResourceRoutes(t *testing.T) {
	resource := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	api := NewBacktestAPI(nil, nil, nil, resource)
	request := httptest.NewRequest(http.MethodGet,
		"/api/v1/backtests/"+exportHandlerRunID+"/exports/"+exportHandlerID, nil)
	response := httptest.NewRecorder()
	api.ServeHTTP(response, request)
	if response.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusNoContent)
	}
}
