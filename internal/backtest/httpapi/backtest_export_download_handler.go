package httpapi

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	exportdomain "github.com/Fatih918/crypto-tools/internal/backtest/export"
	"github.com/Fatih918/crypto-tools/internal/backtest/export/storage"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
)

const xlsxContentType = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"

type backtestExportReader interface {
	Get(context.Context, string) (exportdomain.Metadata, error)
}

// BacktestExportDownloadHandler verifies the complete artifact before sending
// response headers, then streams the already-open file without buffering it.
type BacktestExportDownloadHandler struct {
	exports backtestExportReader
	store   storage.Store
}

func NewBacktestExportDownloadHandler(exports backtestExportReader, store storage.Store) http.Handler {
	return &BacktestExportDownloadHandler{exports: exports, store: store}
}

func (h *BacktestExportDownloadHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	const prefix = "/api/v1/backtests/"
	const marker = "/exports/"
	const suffix = "/download"
	if h == nil || h.exports == nil || h.store == nil {
		writeBacktestJSON(w, http.StatusServiceUnavailable, backtestAPIError{Error: "backtest_export_download_unavailable"})
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeBacktestJSON(w, http.StatusMethodNotAllowed, backtestAPIError{Error: "method_not_allowed"})
		return
	}
	path := strings.TrimPrefix(r.URL.Path, prefix)
	if path == r.URL.Path || !strings.HasSuffix(path, suffix) {
		writeBacktestJSON(w, http.StatusNotFound, backtestAPIError{Error: "not_found"})
		return
	}
	resource := strings.TrimSuffix(path, suffix)
	parts := strings.Split(resource, marker)
	if len(parts) != 2 || !canonicalRunID.MatchString(parts[0]) || !canonicalRunID.MatchString(parts[1]) {
		writeBacktestJSON(w, http.StatusBadRequest, backtestAPIError{Error: "invalid_backtest_export_id"})
		return
	}
	runID, exportID := parts[0], parts[1]
	metadata, err := h.exports.Get(r.Context(), exportID)
	if err != nil {
		if errors.Is(err, database.ErrBacktestExportNotFound) {
			writeBacktestJSON(w, http.StatusNotFound, backtestAPIError{Error: "backtest_export_not_found"})
			return
		}
		writeBacktestJSON(w, http.StatusInternalServerError, backtestAPIError{Error: "backtest_export_read_failed"})
		return
	}
	if metadata.RunID != runID {
		writeBacktestJSON(w, http.StatusNotFound, backtestAPIError{Error: "backtest_export_not_found"})
		return
	}
	if metadata.Status != exportdomain.StatusAvailable {
		writeBacktestJSON(w, http.StatusConflict, backtestAPIError{Error: "backtest_export_not_available"})
		return
	}
	file, err := h.store.OpenVerified(r.Context(), metadata.StorageKey, metadata.ArtifactSHA256, metadata.ArtifactBytes)
	if err != nil {
		// Missing and corrupt artifacts are integrity failures: never return an
		// empty or partially trusted download.
		writeBacktestJSON(w, http.StatusInternalServerError, backtestAPIError{Error: "backtest_export_integrity_failure"})
		return
	}
	defer file.Close()

	filename := fmt.Sprintf("cip-backtest-%s-export-%s.xlsx", runID, exportID)
	w.Header().Set("Content-Type", xlsxContentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	w.Header().Set("Content-Length", fmt.Sprintf("%d", metadata.ArtifactBytes))
	w.Header().Set("ETag", fmt.Sprintf("%q", metadata.ArtifactSHA256))
	w.Header().Set("X-Artifact-SHA256", metadata.ArtifactSHA256)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, no-store")
	w.WriteHeader(http.StatusOK)
	if _, err := io.Copy(w, file); err != nil {
		// Headers are already committed; the server will terminate the stream.
		_ = file.Close()
	}
}

var _ = os.ErrNotExist
