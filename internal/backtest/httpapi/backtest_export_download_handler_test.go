package httpapi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	exportdomain "github.com/Fatih918/crypto-tools/internal/backtest/export"
	"github.com/Fatih918/crypto-tools/internal/backtest/export/storage"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
)

const (
	testExportRunID = "54000000-0000-4000-8000-000000000001"
	testExportID    = "64000000-0000-4000-8000-000000000001"
)

type exportReaderStub struct {
	metadata exportdomain.Metadata
	err      error
}

func (s exportReaderStub) Get(context.Context, string) (exportdomain.Metadata, error) {
	return s.metadata, s.err
}

type exportStoreStub struct {
	reader io.ReadCloser
	err    error
	key    string
	digest string
	bytes  int64
}

func (s *exportStoreStub) Put(context.Context, io.Reader, int64) (storage.Artifact, error) {
	return storage.Artifact{}, errors.New("not implemented")
}

func (s *exportStoreStub) OpenVerified(_ context.Context, key, digest string, size int64) (io.ReadCloser, error) {
	s.key, s.digest, s.bytes = key, digest, size
	return s.reader, s.err
}

func (s *exportStoreStub) Delete(context.Context, string) error { return nil }

func availableExportMetadata() exportdomain.Metadata {
	created := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	available := created.Add(time.Minute)
	return exportdomain.Metadata{
		ExportID: testExportID, RunID: testExportRunID, ExportSchemaVersion: 1,
		Status: exportdomain.StatusAvailable, StorageKey: "opaque-storage-key",
		ArtifactSHA256: strings.Repeat("a", 64), ArtifactBytes: 7,
		CreatedAt: created, UpdatedAt: available, AvailableAt: &available,
	}
}

func failedExportMetadata(metadata exportdomain.Metadata) exportdomain.Metadata {
	metadata.Status = exportdomain.StatusFailed
	metadata.StorageKey = ""
	metadata.ArtifactSHA256 = ""
	metadata.ArtifactBytes = 0
	metadata.AvailableAt = nil
	metadata.FailureCode = "FAILED"
	return metadata
}

func mismatchedRunMetadata(metadata exportdomain.Metadata) exportdomain.Metadata {
	metadata.RunID = "74000000-0000-4000-8000-000000000001"
	return metadata
}

func TestExportDownloadStreamsVerifiedArtifactWithSafeHeaders(t *testing.T) {
	store := &exportStoreStub{reader: io.NopCloser(strings.NewReader("xlsxdata"))}
	handler := NewBacktestExportDownloadHandler(exportReaderStub{metadata: availableExportMetadata()}, store)
	request := httptest.NewRequest(http.MethodGet, "/api/v1/backtests/"+testExportRunID+"/exports/"+testExportID+"/download", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK || response.Body.String() != "xlsxdata" {
		t.Fatalf("response = %d %q", response.Code, response.Body.String())
	}
	if response.Header().Get("Content-Type") != xlsxContentType ||
		response.Header().Get("Content-Length") != "7" ||
		response.Header().Get("X-Artifact-SHA256") != strings.Repeat("a", 64) ||
		response.Header().Get("X-Content-Type-Options") != "nosniff" ||
		!strings.Contains(response.Header().Get("Content-Disposition"), ".xlsx") {
		t.Fatalf("unexpected download headers: %v", response.Header())
	}
	if store.key != "opaque-storage-key" || store.bytes != 7 || store.digest != strings.Repeat("a", 64) {
		t.Fatalf("storage verification arguments were not forwarded: %+v", store)
	}
}

func TestExportDownloadRejectsUnknownUnavailableAndMismatchedExports(t *testing.T) {
	available := availableExportMetadata()
	tests := []struct {
		name   string
		reader exportReaderStub
		want   int
	}{
		{name: "unknown", reader: exportReaderStub{err: database.ErrBacktestExportNotFound}, want: http.StatusNotFound},
		{name: "failed", reader: exportReaderStub{metadata: failedExportMetadata(available)}, want: http.StatusConflict},
		{name: "different run", reader: exportReaderStub{metadata: mismatchedRunMetadata(available)}, want: http.StatusNotFound},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			handler := NewBacktestExportDownloadHandler(test.reader, &exportStoreStub{
				reader: io.NopCloser(strings.NewReader("xlsxdata")),
			})
			request := httptest.NewRequest(http.MethodGet, "/api/v1/backtests/"+testExportRunID+"/exports/"+testExportID+"/download", nil)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != test.want {
				t.Fatalf("status = %d, want %d", response.Code, test.want)
			}
		})
	}
}

func TestExportDownloadFailsClosedOnMissingOrCorruptArtifact(t *testing.T) {
	for _, cause := range []error{io.EOF, storage.ErrIntegrity} {
		store := &exportStoreStub{err: cause}
		handler := NewBacktestExportDownloadHandler(exportReaderStub{metadata: availableExportMetadata()}, store)
		request := httptest.NewRequest(http.MethodGet, "/api/v1/backtests/"+testExportRunID+"/exports/"+testExportID+"/download", nil)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want 500", response.Code)
		}
		if response.Header().Get("Content-Disposition") != "" {
			t.Fatal("integrity failure exposed download headers")
		}
	}
}

func TestExportDownloadValidatesMethodAndIdentifiers(t *testing.T) {
	handler := NewBacktestExportDownloadHandler(
		exportReaderStub{metadata: availableExportMetadata()},
		&exportStoreStub{},
	)
	tests := []struct {
		method string
		path   string
		want   int
	}{
		{
			method: http.MethodPost,
			path:   "/api/v1/backtests/" + testExportRunID + "/exports/" + testExportID + "/download",
			want:   http.StatusMethodNotAllowed,
		},
		{
			method: http.MethodGet,
			path:   "/api/v1/backtests/invalid/exports/" + testExportID + "/download",
			want:   http.StatusBadRequest,
		},
	}
	for _, test := range tests {
		request := httptest.NewRequest(test.method, test.path, nil)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != test.want {
			t.Fatalf("status = %d, want %d", response.Code, test.want)
		}
	}
}

func TestBacktestAPIDispatchesExportDownloadRoute(t *testing.T) {
	download := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	api := NewBacktestAPI(nil, nil, download)
	request := httptest.NewRequest(
		http.MethodGet,
		"/api/v1/backtests/"+testExportRunID+"/exports/"+testExportID+"/download",
		nil,
	)
	response := httptest.NewRecorder()
	api.ServeHTTP(response, request)
	if response.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusNoContent)
	}
}

func TestBacktestAPIReportsUnavailableWithoutExportDownloadHandler(t *testing.T) {
	api := NewBacktestAPI(nil, nil)
	request := httptest.NewRequest(
		http.MethodGet,
		"/api/v1/backtests/"+testExportRunID+"/exports/"+testExportID+"/download",
		nil,
	)
	response := httptest.NewRecorder()
	api.ServeHTTP(response, request)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusServiceUnavailable)
	}
}
