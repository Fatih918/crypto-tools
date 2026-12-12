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
		name string
		reader exportReaderStub
		want int
	}{
		{"unknown", exportReaderStub{err: database.ErrBacktestExportNotFound}, http.StatusNotFound},
		{"failed", exportReaderStub{metadata: func() exportdomain.Metadata { m:=available; m.Status=exportdomain.StatusFailed; m.StorageKey=""; m.ArtifactSHA256=""; m.ArtifactBytes=0; m.AvailableAt=nil; m.FailureCode="FAILED"; return m }()}, http.StatusConflict},
		{"different run", exportReaderStub{metadata: func() exportdomain.Metadata { m:=available; m.RunID="74000000-0000-4000-8000-000000000001"; return m }()}, http.StatusNotFound},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			handler := NewBacktestExportDownloadHandler(test.reader, &exportStoreStub{reader: io.NopCloser(strings.NewReader("xlsxdata"))})
			request := httptest.NewRequest(http.MethodGet, "/api/v1/backtests/"+testExportRunID+"/exports/"+testExportID+"/download", nil)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != test.want { t.Fatalf("status = %d, want %d", response.Code, test.want) }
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
		if response.Code != http.StatusInternalServerError { t.Fatalf("status = %d, want 500", response.Code) }
		if response.Header().Get("Content-Disposition") != "" { t.Fatal("integrity failure exposed download headers") }
	}
}

func TestExportDownloadValidatesMethodAndIdentifiers(t *testing.T) {
	handler := NewBacktestExportDownloadHandler(exportReaderStub{metadata: availableExportMetadata()}, &exportStoreStub{})
	for _, test := range []struct{ method, path string; want int }{
		{http.MethodPost, "/api/v1/backtests/"+testExportRunID+"/exports/"+testExportID+"/download", http.StatusMethodNotAllowed},
		{http.MethodGet, "/api/v1/backtests/../exports/"+testExportID+"/download", http.StatusBadRequest},
	} {
		request := httptest.NewRequest(test.method, test.path, nil)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != test.want { t.Fatalf("status = %d, want %d", response.Code, test.want) }
	}
}
