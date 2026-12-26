package experiment

import (
	"errors"
	"fmt"
	"time"
)

var ErrInvalidTestPartitionEvent = errors.New("invalid test partition execution lifecycle event")

// TestPartitionExecutionEvent is an append-only lifecycle fact for the one
// final test execution authorized by the frozen selection artifact.
type TestPartitionExecutionEvent struct {
	AttemptNumber     int
	Type              string
	OccurredAt        time.Time
	ErrorCode         string
	BacktestRunID     string
	ResultFingerprint string
}

// ValidateTestPartitionEventTransition mirrors the durable attempt semantics
// used by train/validation while keeping final-test lifecycle types isolated.
func ValidateTestPartitionEventTransition(previous *TestPartitionExecutionEvent, next TestPartitionExecutionEvent) error {
	if next.AttemptNumber < 0 || next.OccurredAt.IsZero() || next.OccurredAt.Location() != time.UTC {
		return fmt.Errorf("%w: non-negative attempt and explicit UTC timestamp are required", ErrInvalidTestPartitionEvent)
	}
	if (next.Type == "failed") != (next.ErrorCode != "") {
		return fmt.Errorf("%w: failed events require an error code only", ErrInvalidTestPartitionEvent)
	}
	if next.Type == "succeeded" {
		if !isLowerSHA256(next.ResultFingerprint) {
			return fmt.Errorf("%w: success requires a lowercase SHA-256 result fingerprint", ErrInvalidTestPartitionEvent)
		}
	} else if next.ResultFingerprint != "" {
		return fmt.Errorf("%w: result fingerprint is only valid for success", ErrInvalidTestPartitionEvent)
	}
	switch next.Type {
	case "queued":
		if previous != nil || next.AttemptNumber != 0 || next.BacktestRunID != "" {
			return fmt.Errorf("%w: queued is only the initial event", ErrInvalidTestPartitionEvent)
		}
		return nil
	case "running", "succeeded", "failed", "cancelled":
	default:
		return fmt.Errorf("%w: unknown event type %q", ErrInvalidTestPartitionEvent, next.Type)
	}
	if previous == nil || next.OccurredAt.Before(previous.OccurredAt) {
		return fmt.Errorf("%w: missing previous event or event time regressed", ErrInvalidTestPartitionEvent)
	}
	valid := false
	switch previous.Type {
	case "queued":
		valid = next.Type == "running" && next.AttemptNumber == 1 && next.BacktestRunID != ""
	case "failed":
		valid = next.Type == "running" && next.AttemptNumber == previous.AttemptNumber+1 && next.BacktestRunID != ""
	case "running":
		valid = (next.Type == "succeeded" || next.Type == "failed" || next.Type == "cancelled") &&
			next.AttemptNumber == previous.AttemptNumber && next.BacktestRunID != "" &&
			next.BacktestRunID == previous.BacktestRunID
	}
	if !valid {
		return fmt.Errorf("%w: illegal transition %s -> %s at attempt %d", ErrInvalidTestPartitionEvent, previous.Type, next.Type, next.AttemptNumber)
	}
	return nil
}

func isLowerSHA256(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, r := range value {
		if !(r >= '0' && r <= '9') && !(r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}
