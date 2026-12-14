package experiment

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

var ErrInvalidPartitionEvent = errors.New("invalid partition execution lifecycle event")

type PartitionExecutionEvent struct {
	AttemptNumber     int
	Type              string
	OccurredAt        time.Time
	ErrorCode         string
	BacktestRunID     string
	ResultFingerprint string
}

// ValidatePartitionEventTransition validates the append-only state machine for
// one train/validation execution. A retry creates a new attempt; it never
// rewrites the previous attempt or its M13 run binding.
func ValidatePartitionEventTransition(previous *PartitionExecutionEvent, next PartitionExecutionEvent) error {
	if next.AttemptNumber < 0 || next.OccurredAt.IsZero() || next.OccurredAt.Location() != time.UTC {
		return fmt.Errorf("%w: non-negative attempt and explicit UTC timestamp are required", ErrInvalidPartitionEvent)
	}
	if strings.TrimSpace(next.BacktestRunID) != next.BacktestRunID {
		return fmt.Errorf("%w: M13 run ID must be canonical", ErrInvalidPartitionEvent)
	}
	if (next.Type == "failed") != (next.ErrorCode != "") ||
		strings.TrimSpace(next.ErrorCode) != next.ErrorCode {
		return fmt.Errorf("%w: failed events require a canonical error code only", ErrInvalidPartitionEvent)
	}
	if next.Type == "succeeded" {
		decoded, err := hex.DecodeString(next.ResultFingerprint)
		if err != nil || len(decoded) != sha256.Size || strings.ToLower(next.ResultFingerprint) != next.ResultFingerprint {
			return fmt.Errorf("%w: success requires a lowercase SHA-256 result fingerprint", ErrInvalidPartitionEvent)
		}
	} else if next.ResultFingerprint != "" {
		return fmt.Errorf("%w: result fingerprint is only valid for success", ErrInvalidPartitionEvent)
	}
	if next.Type == "queued" {
		if previous != nil || next.AttemptNumber != 0 || next.BacktestRunID != "" {
			return fmt.Errorf("%w: queued is only the initial event", ErrInvalidPartitionEvent)
		}
		return nil
	}
	if previous == nil {
		return fmt.Errorf("%w: first event must be queued", ErrInvalidPartitionEvent)
	}
	if next.OccurredAt.Before(previous.OccurredAt) {
		return fmt.Errorf("%w: event timestamp precedes previous event", ErrInvalidPartitionEvent)
	}
	valid := false
	switch previous.Type {
	case "queued":
		valid = next.Type == "running" && next.AttemptNumber == 1 && next.BacktestRunID != ""
	case "failed":
		valid = next.Type == "running" && next.AttemptNumber == previous.AttemptNumber+1 && next.BacktestRunID != ""
	case "running":
		valid = (next.Type == "succeeded" || next.Type == "failed" || next.Type == "cancelled") &&
			next.AttemptNumber == previous.AttemptNumber &&
			next.BacktestRunID != "" && next.BacktestRunID == previous.BacktestRunID
	}
	if !valid {
		return fmt.Errorf("%w: illegal transition %s -> %s at attempt %d", ErrInvalidPartitionEvent, previous.Type, next.Type, next.AttemptNumber)
	}
	return nil
}
