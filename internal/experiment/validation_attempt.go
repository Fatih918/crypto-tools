package experiment

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

type ValidationAttemptOutcome string

const (
	ValidationAttemptAccepted  ValidationAttemptOutcome = "accepted"
	ValidationAttemptFailed    ValidationAttemptOutcome = "failed"
	ValidationAttemptCancelled ValidationAttemptOutcome = "cancelled"
)

// ValidationEvaluationAttempt is one immutable terminal submission outcome.
// JobID is present only when the durable queue accepted the submission.
type ValidationEvaluationAttempt struct {
	EvaluationID  string                   `json:"evaluation_id"`
	AttemptNumber int                      `json:"attempt_number"`
	Outcome       ValidationAttemptOutcome `json:"outcome"`
	ErrorCode     string                   `json:"error_code,omitempty"`
	JobID         string                   `json:"job_id,omitempty"`
	OccurredAt    time.Time                `json:"occurred_at"`
	Fingerprint   string                   `json:"fingerprint"`
}

func BuildValidationEvaluationAttempt(evaluationID string, attemptNumber int, outcome ValidationAttemptOutcome, occurredAt time.Time, errorCode string) (ValidationEvaluationAttempt, error) {
	return BuildValidationEvaluationAttemptWithJobID(evaluationID, attemptNumber, outcome, occurredAt, errorCode, "")
}

// BuildValidationEvaluationAttemptWithJobID binds an accepted attempt to the
// exact durable queue job created in the same PostgreSQL transaction.
func BuildValidationEvaluationAttemptWithJobID(evaluationID string, attemptNumber int, outcome ValidationAttemptOutcome, occurredAt time.Time, errorCode, jobID string) (ValidationEvaluationAttempt, error) {
	attempt := ValidationEvaluationAttempt{
		EvaluationID: evaluationID, AttemptNumber: attemptNumber, Outcome: outcome,
		ErrorCode: errorCode, JobID: jobID, OccurredAt: occurredAt,
	}
	if err := attempt.validate(false); err != nil {
		return ValidationEvaluationAttempt{}, err
	}
	payload := struct {
		EvaluationID  string                   `json:"evaluation_id"`
		AttemptNumber int                      `json:"attempt_number"`
		Outcome       ValidationAttemptOutcome `json:"outcome"`
		ErrorCode     string                   `json:"error_code,omitempty"`
		JobID         string                   `json:"job_id,omitempty"`
		OccurredAt    time.Time                `json:"occurred_at"`
	}{attempt.EvaluationID, attempt.AttemptNumber, attempt.Outcome, attempt.ErrorCode, attempt.JobID, attempt.OccurredAt.UTC()}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return ValidationEvaluationAttempt{}, fmt.Errorf("encode validation attempt: %w", err)
	}
	sum := sha256.Sum256(encoded)
	attempt.Fingerprint = hex.EncodeToString(sum[:])
	return attempt, nil
}

func (a ValidationEvaluationAttempt) Validate() error { return a.validate(true) }

func (a ValidationEvaluationAttempt) validate(checkFingerprint bool) error {
	if strings.TrimSpace(a.EvaluationID) != a.EvaluationID || !strings.HasPrefix(a.EvaluationID, "evaluation_") || len(a.EvaluationID) > 256 {
		return errors.New("validation attempt requires a canonical evaluation ID")
	}
	if a.AttemptNumber < 1 || a.AttemptNumber > 1000 {
		return errors.New("validation attempt number must be between 1 and 1000")
	}
	if a.OccurredAt.IsZero() || a.OccurredAt.Location() != time.UTC {
		return errors.New("validation attempt requires an explicit UTC timestamp")
	}
	if a.JobID != "" && !canonicalValidationJobID(a.JobID) {
		return errors.New("validation attempt job ID must be a canonical UUID")
	}
	switch a.Outcome {
	case ValidationAttemptAccepted, ValidationAttemptCancelled:
		if a.ErrorCode != "" {
			return errors.New("accepted/cancelled validation attempts cannot contain an error code")
		}
	case ValidationAttemptFailed:
		if strings.TrimSpace(a.ErrorCode) != a.ErrorCode || len(a.ErrorCode) < 1 || len(a.ErrorCode) > 200 {
			return errors.New("failed validation attempts require a canonical error code")
		}
		if a.JobID != "" {
			return errors.New("failed queue-admission attempts cannot contain a job ID")
		}
	default:
		return fmt.Errorf("unsupported validation attempt outcome %q", a.Outcome)
	}
	if checkFingerprint {
		expected, err := BuildValidationEvaluationAttemptWithJobID(a.EvaluationID, a.AttemptNumber, a.Outcome, a.OccurredAt, a.ErrorCode, a.JobID)
		if err != nil {
			return err
		}
		if a.Fingerprint != expected.Fingerprint {
			return errors.New("validation attempt fingerprint mismatch")
		}
	}
	return nil
}

func canonicalValidationJobID(value string) bool {
	if len(value) != 36 || strings.ToLower(value) != value {
		return false
	}
	for i, r := range value {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if r != '-' {
				return false
			}
			continue
		}
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f')) {
			return false
		}
	}
	return true
}
