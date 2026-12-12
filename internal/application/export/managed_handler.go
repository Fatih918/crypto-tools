package export

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	domain "github.com/Fatih918/crypto-tools/internal/backtest"
	exportdomain "github.com/Fatih918/crypto-tools/internal/backtest/export"
	"github.com/Fatih918/crypto-tools/internal/backtest/export/storage"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
	"github.com/Fatih918/crypto-tools/internal/workersupervisor"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type ManagedHandlerConfig struct {
	PythonExecutable string
	WorkingDir       string
	PythonSourceDir  string
	StagingDir       string
	StorageRoot      string
	MaxArtifactBytes int64
	MaxRows          int64
	MaxLineBytes     int
	MaxInputBytes    int64
}

type exportQueue interface {
	AssertLeaseInTx(context.Context, pgx.Tx, string, string) error
	CompleteInTx(context.Context, pgx.Tx, string, string, map[string]any) error
	FailInTx(context.Context, pgx.Tx, string, string, jobs.JobError, time.Duration) (string, error)
}

type exportRepository interface {
	Get(context.Context, string) (exportdomain.Metadata, error)
	StartInTx(context.Context, pgx.Tx, string, string, string, time.Time) error
	RetryInTx(context.Context, pgx.Tx, string, bool, string, time.Time) error
	PublishAvailableInTx(context.Context, pgx.Tx, string, string, string, string, string, int64, time.Time) error
}

type exportRunReader interface {
	Get(context.Context, string) (domain.BacktestRunManifest, error)
}

type ManagedHandler struct {
	beginner interface {
		Begin(context.Context) (pgx.Tx, error)
	}
	queue   exportQueue
	exports exportRepository
	runs    exportRunReader
	results ResultReader
	store   storage.Store
	config  ManagedHandlerConfig
	now     func() time.Time
}

type exportJobRef struct {
	exportID string
	version  int
}

type exportExecution struct {
	exportID string
	staging  string
}

func NewManagedHandler(pool *pgxpool.Pool, config ManagedHandlerConfig) (*ManagedHandler, error) {
	if pool == nil {
		return nil, errors.New("PostgreSQL pool is required")
	}
	if strings.TrimSpace(config.StagingDir) == "" || strings.TrimSpace(config.StorageRoot) == "" || config.MaxArtifactBytes < 1 {
		return nil, errors.New("staging directory, storage root and positive artifact size limit are required")
	}
	queue, err := jobs.NewRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize export job repository: %w", err)
	}
	exports, err := database.NewBacktestExportRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize export repository: %w", err)
	}
	runs, err := database.NewBacktestRunRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize backtest run reader: %w", err)
	}
	results, err := database.NewBacktestResultRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize backtest result reader: %w", err)
	}
	store, err := storage.NewLocalFS(config.StorageRoot)
	if err != nil {
		return nil, fmt.Errorf("initialize export artifact store: %w", err)
	}
	return NewManagedHandlerWithDependencies(pool, queue, exports, runs, results, store, config)
}

func NewManagedHandlerWithDependencies(
	beginner interface {
		Begin(context.Context) (pgx.Tx, error)
	},
	queue exportQueue,
	exports exportRepository,
	runs exportRunReader,
	results ResultReader,
	store storage.Store,
	config ManagedHandlerConfig,
) (*ManagedHandler, error) {
	if beginner == nil || queue == nil || exports == nil || runs == nil || results == nil || store == nil {
		return nil, errors.New("transaction manager, repositories and artifact store are required")
	}
	if strings.TrimSpace(config.StagingDir) == "" || strings.TrimSpace(config.StorageRoot) == "" || config.MaxArtifactBytes < 1 {
		return nil, errors.New("staging directory, storage root and positive artifact size limit are required")
	}
	if config.MaxRows == 0 {
		config.MaxRows = defaultProcessMaxRows
	}
	if config.MaxLineBytes == 0 {
		config.MaxLineBytes = defaultProcessLineBytes
	}
	if config.MaxInputBytes == 0 {
		config.MaxInputBytes = defaultProcessInputBytes
	}
	if config.MaxRows < 1 || config.MaxRows > defaultProcessMaxRows || config.MaxLineBytes < 1 || config.MaxInputBytes < 1 {
		return nil, errors.New("export row limit must be 1..500000 and stream byte limits must be positive")
	}
	return &ManagedHandler{
		beginner: beginner, queue: queue, exports: exports, runs: runs,
		results: results, store: store, config: config,
		now: func() time.Time { return time.Now().UTC() },
	}, nil
}

func (h *ManagedHandler) Start(ctx context.Context, job jobs.Job, workerID string) error {
	ref, err := parseExportJob(job)
	if err != nil {
		return permanentExportError("INVALID_EXPORT_JOB", err)
	}
	tx, err := h.beginner.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin export start: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if err := h.queue.AssertLeaseInTx(ctx, tx, job.ID, workerID); err != nil {
		return err
	}
	if err := h.exports.StartInTx(ctx, tx, ref.exportID, job.ID, workerID, h.timestamp()); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit export start: %w", err)
	}
	return nil
}

func (h *ManagedHandler) Execute(ctx context.Context, job jobs.Job) (any, error) {
	ref, err := parseExportJob(job)
	if err != nil {
		return nil, permanentExportError("INVALID_EXPORT_JOB", err)
	}
	metadata, err := h.exports.Get(ctx, ref.exportID)
	if errors.Is(err, database.ErrBacktestExportNotFound) {
		return nil, permanentExportError("EXPORT_METADATA_NOT_FOUND", err)
	}
	if err != nil {
		return nil, fmt.Errorf("load export metadata: %w", err)
	}
	if metadata.Status != exportdomain.StatusRunning {
		return nil, permanentExportError("EXPORT_STATE_INVALID", fmt.Errorf("export status is %q, want running", metadata.Status))
	}
	if metadata.ExportSchemaVersion != ref.version {
		return nil, permanentExportError("EXPORT_SCHEMA_MISMATCH", errors.New("job and export schema versions differ"))
	}
	manifest, err := h.runs.Get(ctx, metadata.RunID)
	if err != nil {
		return nil, fmt.Errorf("load source run manifest: %w", err)
	}
	if manifest.Status != domain.BacktestRunSucceeded {
		return nil, permanentExportError("EXPORT_SOURCE_NOT_SUCCEEDED", errors.New("source backtest run is not succeeded"))
	}
	summary, err := h.results.ReadSummary(ctx, metadata.RunID)
	if errors.Is(err, database.ErrBacktestResultNotFound) || errors.Is(err, database.ErrInvalidBacktestResult) {
		return nil, permanentExportError("EXPORT_SOURCE_INVALID", err)
	}
	if err != nil {
		return nil, fmt.Errorf("load persisted result summary: %w", err)
	}
	if summary.RunID != metadata.RunID || summary.ResultSchemaVersion < 1 {
		return nil, permanentExportError("EXPORT_SOURCE_INVALID", errors.New("persisted result summary identity is invalid"))
	}
	input, err := json.Marshal(manifest.Input)
	if err != nil {
		return nil, fmt.Errorf("encode export configuration: %w", err)
	}
	provenance, err := json.Marshal(map[string]any{
		"input_fingerprint":     manifest.InputFingerprint,
		"result_fingerprint":    summary.ResultFingerprint,
		"result_schema_version": summary.ResultSchemaVersion,
		"dataset":               manifest.Input.Dataset,
		"scopes":                manifest.Input.Scopes,
		"evaluation_range":      manifest.Input.Range,
		"engine_version":        manifest.Input.EngineVersion,
		"warnings":              manifest.Warnings,
		"missing_data":          manifest.MissingData,
	})
	if err != nil {
		return nil, fmt.Errorf("encode export provenance: %w", err)
	}
	metadataHeader, err := json.Marshal(map[string]any{
		"run_id":                metadata.RunID,
		"export_id":             metadata.ExportID,
		"result_fingerprint":    summary.ResultFingerprint,
		"result_schema_version": summary.ResultSchemaVersion,
		"export_schema_version": metadata.ExportSchemaVersion,
		"generated_at":          h.timestamp().Format(time.RFC3339Nano),
		"initial_equity":        manifest.Input.Portfolio.InitialCash,
	})
	if err != nil {
		return nil, fmt.Errorf("encode export metadata: %w", err)
	}
	if err := os.MkdirAll(h.config.StagingDir, 0o700); err != nil {
		return nil, fmt.Errorf("create export staging directory: %w", err)
	}
	nonce, err := newExportUUID()
	if err != nil {
		return nil, fmt.Errorf("generate unique staging identity: %w", err)
	}
	staging := h.stagingPath(metadata.ExportID, job.ID, nonce)
	if _, err := os.Lstat(staging); err == nil {
		return nil, permanentExportError("EXPORT_STAGING_COLLISION", errors.New("staging output path already exists"))
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("inspect export staging path: %w", err)
	}
	source, err := NewReportSource(h.results, 100, h.config.MaxRows)
	if err != nil {
		return nil, err
	}
	process, err := NewXLSXProcess(XLSXProcessConfig{
		PythonExecutable: h.config.PythonExecutable,
		WorkingDir:       h.config.WorkingDir,
		PythonSourceDir:  h.config.PythonSourceDir,
		OutputPath:       staging,
		MaxRows:          h.config.MaxRows,
		MaxLineBytes:     h.config.MaxLineBytes,
		MaxInputBytes:    h.config.MaxInputBytes,
	}, source)
	if err != nil {
		return nil, err
	}
	created, err := process.Generate(ctx, metadata.RunID, XLSXHeaders{
		Metadata: metadataHeader, Metrics: summary.Metrics,
		Configuration: input, Provenance: provenance,
	})
	if errors.Is(err, ErrReportRowLimit) || errors.Is(err, database.ErrBacktestResultNotFound) || errors.Is(err, database.ErrInvalidBacktestResult) {
		return nil, permanentExportError("EXPORT_SOURCE_INVALID", err)
	}
	if err != nil {
		return nil, err
	}
	return exportExecution{exportID: metadata.ExportID, staging: created}, nil
}

func (h *ManagedHandler) FinalizeSuccess(ctx context.Context, job jobs.Job, workerID string, value any) error {
	ref, err := parseExportJob(job)
	if err != nil {
		return permanentExportError("INVALID_EXPORT_JOB", err)
	}
	output, ok := value.(exportExecution)
	if !ok || output.exportID != ref.exportID || output.staging == "" {
		return permanentExportError("INVALID_EXPORT_OUTPUT", errors.New("export output does not match queue job"))
	}
	file, err := os.Open(output.staging)
	if err != nil {
		_ = os.Remove(output.staging)
		return fmt.Errorf("open generated XLSX: %w", err)
	}
	artifact, putErr := h.store.Put(ctx, file, h.config.MaxArtifactBytes)
	closeErr := file.Close()
	_ = os.Remove(output.staging)
	if putErr != nil {
		return fmt.Errorf("persist XLSX artifact: %w", putErr)
	}
	if closeErr != nil {
		_ = h.store.Delete(context.Background(), artifact.Key)
		return fmt.Errorf("close generated XLSX: %w", closeErr)
	}
	tx, err := h.beginner.Begin(ctx)
	if err != nil {
		_ = h.store.Delete(context.Background(), artifact.Key)
		return fmt.Errorf("begin export publication: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	at := h.timestamp()
	if err := h.exports.PublishAvailableInTx(ctx, tx, ref.exportID, job.ID, workerID,
		artifact.Key, artifact.SHA256, artifact.Bytes, at); err != nil {
		_ = h.store.Delete(context.Background(), artifact.Key)
		if errors.Is(err, database.ErrBacktestExportCancellationRequested) {
			return jobs.ErrCancellationRequested
		}
		return fmt.Errorf("publish export metadata: %w", err)
	}
	if err := h.queue.CompleteInTx(ctx, tx, job.ID, workerID, map[string]any{
		"export_id": ref.exportID, "status": string(exportdomain.StatusAvailable),
		"artifact_sha256": artifact.SHA256, "artifact_bytes": artifact.Bytes,
	}); err != nil {
		_ = h.store.Delete(context.Background(), artifact.Key)
		return fmt.Errorf("complete export queue job: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		// Commit outcome can be ambiguous after a connection failure. Keep the
		// artifact so a possibly committed available row never points to a
		// missing file; reconciliation can remove an unreferenced orphan.
		return fmt.Errorf("commit export publication (artifact retained for reconciliation): %w", err)
	}
	return nil
}

func (h *ManagedHandler) FinalizeFailure(ctx context.Context, job jobs.Job, workerID string, failure jobs.JobError, retryDelay time.Duration) (string, error) {
	ref, err := parseExportJob(job)
	if err != nil {
		return "", permanentExportError("INVALID_EXPORT_JOB", err)
	}
	tx, err := h.beginner.Begin(ctx)
	if err != nil {
		return "", fmt.Errorf("begin export failure finalization: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	status, err := h.queue.FailInTx(ctx, tx, job.ID, workerID, failure, retryDelay)
	if err != nil {
		return "", err
	}
	retry := status == "queued"
	failureCode := failure.Code
	if retry {
		failureCode = ""
	}
	if status == "cancelled" {
		failureCode = "EXPORT_CANCELLED"
	}
	if err := h.exports.RetryInTx(ctx, tx, ref.exportID, retry, failureCode, h.timestamp()); err != nil {
		return "", fmt.Errorf("update export failure lifecycle: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return "", fmt.Errorf("commit export failure: %w", err)
	}
	h.cleanupStaging(ref.exportID, job.ID)
	return status, nil
}

func (h *ManagedHandler) FinalizeCancellation(ctx context.Context, job jobs.Job, workerID string) error {
	status, err := h.FinalizeFailure(ctx, job, workerID, jobs.JobError{
		Code: "EXPORT_CANCELLED", Message: "export cancellation was requested", Retryable: false,
	}, 0)
	if err != nil {
		return err
	}
	if status != "cancelled" {
		return fmt.Errorf("export cancellation finalizer returned queue status %q", status)
	}
	return nil
}

func (h *ManagedHandler) stagingPath(exportID, jobID, nonce string) string {
	return filepath.Join(h.config.StagingDir, exportID+"-"+jobID+"-"+nonce+".xlsx")
}

func (h *ManagedHandler) cleanupStaging(exportID, jobID string) {
	matches, err := filepath.Glob(filepath.Join(h.config.StagingDir, exportID+"-"+jobID+"-*.xlsx"))
	if err != nil {
		return
	}
	for _, path := range matches {
		_ = os.Remove(path)
	}
}

func parseExportJob(job jobs.Job) (exportJobRef, error) {
	if job.JobType != XLSXExportJobType || job.SchemaVersion != XLSXExportJobSchema || !isCanonicalExportUUID(job.ID) {
		return exportJobRef{}, errors.New("unsupported XLSX export queue job identity or schema")
	}
	if len(job.Payload) != 2 {
		return exportJobRef{}, errors.New("XLSX export payload must contain exactly export_id and export_schema_version")
	}
	id, ok := job.Payload["export_id"].(string)
	if !ok || !isCanonicalExportUUID(id) {
		return exportJobRef{}, errors.New("export_id must be a canonical string")
	}
	version, ok := exportIntegerPayload(job.Payload["export_schema_version"])
	if !ok || version != XLSXExportSchemaVersion {
		return exportJobRef{}, fmt.Errorf("unsupported export schema version %d", version)
	}
	return exportJobRef{exportID: id, version: version}, nil
}

func permanentExportError(code string, cause error) error {
	return classifiedExportError{failure: jobs.JobError{Code: code, Message: cause.Error(), Retryable: false}, cause: cause}
}

type classifiedExportError struct {
	failure jobs.JobError
	cause   error
}

func (e classifiedExportError) Error() string             { return e.failure.Code + ": " + e.failure.Message }
func (e classifiedExportError) Unwrap() error             { return e.cause }
func (e classifiedExportError) JobFailure() jobs.JobError { return e.failure }

func (h *ManagedHandler) timestamp() time.Time { return h.now().UTC() }

var _ workersupervisor.ManagedJobHandler = (*ManagedHandler)(nil)

func exportIntegerPayload(value any) (int, bool) {
	switch typed := value.(type) {
	case int:
		return typed, true
	case int32:
		return int(typed), true
	case int64:
		if int64(int(typed)) != typed {
			return 0, false
		}
		return int(typed), true
	case float64:
		if typed < 1 || typed > float64(^uint(0)>>1) || typed != float64(int(typed)) {
			return 0, false
		}
		return int(typed), true
	default:
		return 0, false
	}
}

func isCanonicalExportUUID(value string) bool {
	if len(value) != 36 {
		return false
	}
	for index, char := range value {
		switch index {
		case 8, 13, 18, 23:
			if char != '-' {
				return false
			}
		default:
			if !((char >= '0' && char <= '9') || (char >= 'a' && char <= 'f')) {
				return false
			}
		}
	}
	return true
}
