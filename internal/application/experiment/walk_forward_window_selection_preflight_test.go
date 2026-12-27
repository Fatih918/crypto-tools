package experiment

import (
	"context"
	"errors"
	"strings"
	"testing"

	domainExperiment "github.com/Fatih918/crypto-tools/internal/experiment"
)

type walkForwardWindowSelectionReaderStub struct {
	artifact domainExperiment.WalkForwardWindowSelection
	err      error
}

func (s walkForwardWindowSelectionReaderStub) Get(context.Context, string, string, string) (domainExperiment.WalkForwardWindowSelection, error) {
	return s.artifact, s.err
}

func TestWalkForwardWindowSelectionPreflightRunsOnlyAfterExactIntegrityRead(t *testing.T) {
	scheduleFingerprint, windowID := strings.Repeat("a", 64), strings.Repeat("b", 64)
	artifact := domainExperiment.WalkForwardWindowSelection{ScheduleFingerprint: scheduleFingerprint, WindowID: windowID}
	preflight, err := NewWalkForwardWindowSelectionPreflight(walkForwardWindowSelectionReaderStub{artifact: artifact})
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	err = preflight.Run(context.Background(), "experiment", scheduleFingerprint, windowID, func(_ context.Context, got domainExperiment.WalkForwardWindowSelection) error {
		calls++
		if got.WindowID != windowID || got.ScheduleFingerprint != scheduleFingerprint {
			t.Fatalf("unexpected selection reference: %+v", got)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("run after valid preflight: %v", err)
	}
	if calls != 1 {
		t.Fatalf("downstream callback calls = %d, want 1", calls)
	}
}

func TestWalkForwardWindowSelectionPreflightRejectsCrossWindowArtifactBeforeRun(t *testing.T) {
	scheduleFingerprint, requestedWindow := strings.Repeat("a", 64), strings.Repeat("b", 64)
	artifact := domainExperiment.WalkForwardWindowSelection{ScheduleFingerprint: scheduleFingerprint, WindowID: strings.Repeat("c", 64)}
	preflight, err := NewWalkForwardWindowSelectionPreflight(walkForwardWindowSelectionReaderStub{artifact: artifact})
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	err = preflight.Run(context.Background(), "experiment", scheduleFingerprint, requestedWindow, func(context.Context, domainExperiment.WalkForwardWindowSelection) error { calls++; return nil })
	if !errors.Is(err, ErrInvalidWalkForwardWindowSelectionReference) {
		t.Fatalf("cross-window error = %v", err)
	}
	if calls != 0 {
		t.Fatalf("downstream callback calls after cross-window rejection = %d, want 0", calls)
	}
}

func TestWalkForwardWindowSelectionPreflightPropagatesIntegrityFailureBeforeRun(t *testing.T) {
	integrityErr := errors.New("persisted selection digest mismatch")
	preflight, err := NewWalkForwardWindowSelectionPreflight(walkForwardWindowSelectionReaderStub{err: integrityErr})
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	err = preflight.Run(context.Background(), "experiment", strings.Repeat("a", 64), strings.Repeat("b", 64), func(context.Context, domainExperiment.WalkForwardWindowSelection) error { calls++; return nil })
	if !errors.Is(err, integrityErr) {
		t.Fatalf("integrity error = %v, want wrapped %v", err, integrityErr)
	}
	if calls != 0 {
		t.Fatalf("downstream callback calls after integrity failure = %d, want 0", calls)
	}
}

func TestNewWalkForwardWindowSelectionPreflightRequiresReader(t *testing.T) {
	if _, err := NewWalkForwardWindowSelectionPreflight(nil); err == nil {
		t.Fatal("nil selection reader was accepted")
	}
}
