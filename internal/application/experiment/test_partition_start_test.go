package experiment

import (
	"errors"
	"testing"

	domain "github.com/Fatih918/crypto-tools/internal/experiment"
)

func TestResolveTestPartitionStart(t *testing.T) {
	t.Run("initial queued creates first run", func(t *testing.T) {
		got, err := resolveTestPartitionStart(domain.TestPartitionExecutionEvent{
			AttemptNumber: 0, Type: "queued",
		}, "run-first")
		if err != nil {
			t.Fatal(err)
		}
		if got.BacktestRunID != "run-first" || got.AttemptNumber != 1 || !got.Created {
			t.Fatalf("unexpected first-start decision: %+v", got)
		}
	})

	t.Run("failed attempt creates a new run", func(t *testing.T) {
		got, err := resolveTestPartitionStart(domain.TestPartitionExecutionEvent{
			AttemptNumber: 2, Type: "failed", BacktestRunID: "run-previous", ErrorCode: "TRANSIENT",
		}, "run-next")
		if err != nil {
			t.Fatal(err)
		}
		if got.BacktestRunID != "run-next" || got.AttemptNumber != 3 || !got.Created {
			t.Fatalf("unexpected retry decision: %+v", got)
		}
	})

	t.Run("reject running event with terminal metadata", func(t *testing.T) {
		for _, latest := range []domain.TestPartitionExecutionEvent{
			{AttemptNumber: 1, Type: "running", BacktestRunID: "run-active", ErrorCode: "FAILED"},
			{AttemptNumber: 1, Type: "running", BacktestRunID: "run-active", ResultFingerprint: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
		} {
			if _, err := resolveTestPartitionStart(latest, "run-next"); !errors.Is(err, ErrInvalidTestPartitionStart) {
				t.Fatalf("event %+v error = %v, want ErrInvalidTestPartitionStart", latest, err)
			}
		}
	})

	t.Run("running attempt reuses exact run", func(t *testing.T) {
		got, err := resolveTestPartitionStart(domain.TestPartitionExecutionEvent{
			AttemptNumber: 2, Type: "running", BacktestRunID: "run-active",
		}, "unused-proposal")
		if err != nil {
			t.Fatal(err)
		}
		if got.BacktestRunID != "run-active" || got.AttemptNumber != 2 || got.Created {
			t.Fatalf("unexpected resume decision: %+v", got)
		}
	})

	for _, state := range []string{"succeeded", "cancelled", "", "queued"} {
		t.Run("reject terminal or malformed state "+state, func(t *testing.T) {
			// A queued event is valid only as the initial ledger event
			// (attempt 0, no run binding). This case deliberately supplies
			// malformed queued history so it must be rejected.
			latest := domain.TestPartitionExecutionEvent{AttemptNumber: 1, Type: state, BacktestRunID: "run-bound"}
			if _, err := resolveTestPartitionStart(latest, "run-new"); !errors.Is(err, ErrInvalidTestPartitionStart) {
				t.Fatalf("error = %v, want ErrInvalidTestPartitionStart", err)
			}
		})
	}

	t.Run("reject malformed attempt and missing run", func(t *testing.T) {
		cases := []domain.TestPartitionExecutionEvent{
			{AttemptNumber: 0, Type: "failed", BacktestRunID: "run-old", ErrorCode: "TRANSIENT"},
			{AttemptNumber: 1, Type: "failed", ErrorCode: "TRANSIENT"},
			{AttemptNumber: 1, Type: "failed", BacktestRunID: "run-old"},
			{AttemptNumber: 1, Type: "running"},
		}
		for _, latest := range cases {
			if _, err := resolveTestPartitionStart(latest, "run-new"); !errors.Is(err, ErrInvalidTestPartitionStart) {
				t.Fatalf("event %+v error = %v, want ErrInvalidTestPartitionStart", latest, err)
			}
		}
	})

	t.Run("reject retry that reuses failed run ID", func(t *testing.T) {
		latest := domain.TestPartitionExecutionEvent{
			AttemptNumber: 2, Type: "failed", BacktestRunID: "run-previous", ErrorCode: "TRANSIENT",
		}
		if _, err := resolveTestPartitionStart(latest, "run-previous"); !errors.Is(err, ErrInvalidTestPartitionStart) {
			t.Fatalf("error = %v, want ErrInvalidTestPartitionStart", err)
		}
	})

	t.Run("reject missing proposed run ID", func(t *testing.T) {
		if _, err := resolveTestPartitionStart(domain.TestPartitionExecutionEvent{Type: "queued"}, " "); !errors.Is(err, ErrInvalidTestPartitionStart) {
			t.Fatalf("error = %v, want ErrInvalidTestPartitionStart", err)
		}
	})
}
