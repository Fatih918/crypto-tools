// Package workerprotocol defines the Go side of the Python worker JSONL contract.
package workerprotocol

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"time"
)

const (
	JobSchemaVersion    = "cip.job.v1"
	ResultSchemaVersion = "cip.result.v1"
)

var (
	ErrInvalidEnvelope = errors.New("invalid worker envelope")
	uuidPattern        = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	jobTypePattern     = regexp.MustCompile(`^[a-z][a-z0-9_.-]{1,127}$`)
)

type JobEnvelope struct {
	SchemaVersion string         `json:"schema_version"`
	JobID         string         `json:"job_id"`
	JobType       string         `json:"job_type"`
	CreatedAt     time.Time      `json:"created_at"`
	CorrelationID string         `json:"correlation_id"`
	Payload       map[string]any `json:"payload"`
}

type ResultError struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Retryable bool   `json:"retryable"`
}

type JobResult struct {
	SchemaVersion string         `json:"schema_version"`
	JobID         string         `json:"job_id"`
	Status        string         `json:"status"`
	StartedAt     time.Time      `json:"started_at"`
	CompletedAt   time.Time      `json:"completed_at"`
	WorkerVersion string         `json:"worker_version"`
	Output        map[string]any `json:"output,omitempty"`
	Error         *ResultError   `json:"error,omitempty"`
}

func (job JobEnvelope) Validate() error {
	if job.SchemaVersion != JobSchemaVersion {
		return fmt.Errorf("%w: unsupported job schema version %q", ErrInvalidEnvelope, job.SchemaVersion)
	}
	if !uuidPattern.MatchString(job.JobID) || !uuidPattern.MatchString(job.CorrelationID) {
		return fmt.Errorf("%w: job and correlation IDs must be UUIDs", ErrInvalidEnvelope)
	}
	if !jobTypePattern.MatchString(job.JobType) {
		return fmt.Errorf("%w: invalid job type", ErrInvalidEnvelope)
	}
	if job.CreatedAt.IsZero() || job.Payload == nil {
		return fmt.Errorf("%w: created_at and object payload are required", ErrInvalidEnvelope)
	}
	return nil
}

func EncodeJob(job JobEnvelope) ([]byte, error) {
	if err := job.Validate(); err != nil {
		return nil, err
	}
	job.CreatedAt = job.CreatedAt.UTC()
	encoded, err := json.Marshal(job)
	if err != nil {
		return nil, fmt.Errorf("%w: encode job: %v", ErrInvalidEnvelope, err)
	}
	return encoded, nil
}

// DecodeResult validates a worker response and binds it to the job that was sent.
// Unknown JSON fields are ignored to preserve forward-compatible metadata.
func DecodeResult(data []byte, expectedJobID string) (JobResult, error) {
	var result JobResult
	decoder := json.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&result); err != nil {
		return JobResult{}, fmt.Errorf("%w: decode result: %v", ErrInvalidEnvelope, err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return JobResult{}, fmt.Errorf("%w: trailing data after result", ErrInvalidEnvelope)
	}
	if result.SchemaVersion != ResultSchemaVersion {
		return JobResult{}, fmt.Errorf("%w: unsupported result schema version %q", ErrInvalidEnvelope, result.SchemaVersion)
	}
	if !uuidPattern.MatchString(result.JobID) || result.JobID != expectedJobID {
		return JobResult{}, fmt.Errorf("%w: result job ID does not match dispatched job", ErrInvalidEnvelope)
	}
	if result.Status != "succeeded" && result.Status != "failed" && result.Status != "cancelled" {
		return JobResult{}, fmt.Errorf("%w: invalid result status %q", ErrInvalidEnvelope, result.Status)
	}
	if result.StartedAt.IsZero() || result.CompletedAt.IsZero() || result.CompletedAt.Before(result.StartedAt) {
		return JobResult{}, fmt.Errorf("%w: invalid result timestamps", ErrInvalidEnvelope)
	}
	if result.WorkerVersion == "" {
		return JobResult{}, fmt.Errorf("%w: worker version is required", ErrInvalidEnvelope)
	}
	if result.Status == "failed" && (result.Error == nil || result.Error.Code == "" || result.Error.Message == "") {
		return JobResult{}, fmt.Errorf("%w: failed result requires a typed error", ErrInvalidEnvelope)
	}
	if result.Status == "succeeded" && result.Error != nil {
		return JobResult{}, fmt.Errorf("%w: successful result cannot contain an error", ErrInvalidEnvelope)
	}
	return result, nil
}
