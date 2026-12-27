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
    ValidationAttemptAccepted ValidationAttemptOutcome = "accepted"
    ValidationAttemptFailed ValidationAttemptOutcome = "failed"
    ValidationAttemptCancelled ValidationAttemptOutcome = "cancelled"
)

// ValidationEvaluationAttempt is one immutable, terminal submission outcome.
// A retry is a new monotonically increasing attempt number, never an update.
type ValidationEvaluationAttempt struct {
    EvaluationID string `json:"evaluation_id"`
    AttemptNumber int `json:"attempt_number"`
    Outcome ValidationAttemptOutcome `json:"outcome"`
    ErrorCode string `json:"error_code,omitempty"`
    OccurredAt time.Time `json:"occurred_at"`
    Fingerprint string `json:"fingerprint"`
}

func BuildValidationEvaluationAttempt(evaluationID string, attemptNumber int, outcome ValidationAttemptOutcome, occurredAt time.Time, errorCode string) (ValidationEvaluationAttempt, error) {
    attempt := ValidationEvaluationAttempt{
        EvaluationID: evaluationID,
        AttemptNumber: attemptNumber,
        Outcome: outcome,
        ErrorCode: errorCode,
        OccurredAt: occurredAt,
    }
    if err := attempt.validate(false); err != nil {
        return ValidationEvaluationAttempt{}, err
    }
    payload := struct {
        EvaluationID string `json:"evaluation_id"`
        AttemptNumber int `json:"attempt_number"`
        Outcome ValidationAttemptOutcome `json:"outcome"`
        ErrorCode string `json:"error_code,omitempty"`
        OccurredAt time.Time `json:"occurred_at"`
    }{attempt.EvaluationID, attempt.AttemptNumber, attempt.Outcome, attempt.ErrorCode, attempt.OccurredAt.UTC()}
    encoded, err := json.Marshal(payload)
    if err != nil { return ValidationEvaluationAttempt{}, fmt.Errorf("encode validation attempt: %w", err) }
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
    switch a.Outcome {
    case ValidationAttemptAccepted, ValidationAttemptCancelled:
        if a.ErrorCode != "" { return errors.New("accepted/cancelled validation attempts cannot contain an error code") }
    case ValidationAttemptFailed:
        if strings.TrimSpace(a.ErrorCode) != a.ErrorCode || len(a.ErrorCode) < 1 || len(a.ErrorCode) > 200 {
            return errors.New("failed validation attempts require a canonical error code")
        }
    default:
        return fmt.Errorf("unsupported validation attempt outcome %q", a.Outcome)
    }
    if checkFingerprint {
        expected, err := BuildValidationEvaluationAttempt(a.EvaluationID, a.AttemptNumber, a.Outcome, a.OccurredAt, a.ErrorCode)
        if err != nil { return err }
        if a.Fingerprint != expected.Fingerprint { return errors.New("validation attempt fingerprint mismatch") }
    }
    return nil
}
