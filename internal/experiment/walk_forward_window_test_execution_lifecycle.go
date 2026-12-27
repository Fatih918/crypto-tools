package experiment

import (
	"errors"
	"fmt"
	"time"
)

var ErrInvalidWalkForwardWindowTestExecutionEvent = errors.New("invalid walk-forward window test execution lifecycle event")

// WalkForwardWindowTestExecutionEvent is an append-only lifecycle fact for
// one immutable window test execution.
type WalkForwardWindowTestExecutionEvent struct {
	AttemptNumber     int       `json:"attempt_number"`
	Type              string    `json:"event_type"`
	OccurredAt        time.Time `json:"occurred_at"`
	ErrorCode         string    `json:"error_code,omitempty"`
	BacktestRunID     string    `json:"backtest_run_id,omitempty"`
	ResultFingerprint string    `json:"result_fingerprint,omitempty"`
}

// ValidateWalkForwardWindowTestExecutionEventTransition enforces the durable
// state machine independently of PostgreSQL storage.
func ValidateWalkForwardWindowTestExecutionEventTransition(
	previous *WalkForwardWindowTestExecutionEvent,
	next WalkForwardWindowTestExecutionEvent,
) error {
	if next.AttemptNumber < 0 || next.OccurredAt.IsZero() {
		return fmt.Errorf("%w: non-negative attempt and explicit timestamp are required", ErrInvalidWalkForwardWindowTestExecutionEvent)
	}
	if next.OccurredAt.Location() != time.UTC {
		_, offset := next.OccurredAt.Zone()
		if offset != 0 {
			return fmt.Errorf("%w: timestamp must be UTC", ErrInvalidWalkForwardWindowTestExecutionEvent)
		}
	}
	if (next.Type == "failed") != (next.ErrorCode != "") {
		return fmt.Errorf("%w: failed events require an error code only", ErrInvalidWalkForwardWindowTestExecutionEvent)
	}
	if next.Type == "succeeded" {
		if !isLowerSHA256(next.ResultFingerprint) {
			return fmt.Errorf("%w: success requires a lowercase SHA-256 result fingerprint", ErrInvalidWalkForwardWindowTestExecutionEvent)
		}
	} else if next.ResultFingerprint != "" {
		return fmt.Errorf("%w: result fingerprint is only valid for success", ErrInvalidWalkForwardWindowTestExecutionEvent)
	}
	switch next.Type {
	case "queued":
		if previous != nil || next.AttemptNumber != 0 || next.BacktestRunID != "" || next.ErrorCode != "" || next.ResultFingerprint != "" {
			return fmt.Errorf("%w: queued is only the initial unbound event", ErrInvalidWalkForwardWindowTestExecutionEvent)
		}
		return nil
	case "running", "succeeded", "failed", "cancelled":
	default:
		return fmt.Errorf("%w: unknown event type %q", ErrInvalidWalkForwardWindowTestExecutionEvent, next.Type)
	}
	if previous == nil || next.OccurredAt.Before(previous.OccurredAt) {
		return fmt.Errorf("%w: missing previous event or event time regressed", ErrInvalidWalkForwardWindowTestExecutionEvent)
	}
	valid := false
	switch previous.Type {
	case "queued":
		valid = next.Type == "running" && next.AttemptNumber == 1 && next.BacktestRunID != ""
	case "failed":
		valid = next.Type == "running" && next.AttemptNumber == previous.AttemptNumber+1 && next.BacktestRunID != "" &&
			next.BacktestRunID != previous.BacktestRunID
	case "running":
		valid = (next.Type == "succeeded" || next.Type == "failed" || next.Type == "cancelled") &&
			next.AttemptNumber == previous.AttemptNumber && next.BacktestRunID != "" &&
			next.BacktestRunID == previous.BacktestRunID
	}
	if !valid {
		return fmt.Errorf("%w: illegal transition %s -> %s at attempt %d", ErrInvalidWalkForwardWindowTestExecutionEvent, previous.Type, next.Type, next.AttemptNumber)
	}
	return nil
}
