package experiment

import (
	"context"
	"errors"
	"fmt"

	domainExperiment "github.com/Fatih918/crypto-tools/internal/experiment"
)

var ErrInvalidWalkForwardWindowSelectionReference = errors.New("invalid walk-forward window-selection reference")

type walkForwardWindowSelectionReader interface {
	Get(context.Context, string, string, string) (domainExperiment.WalkForwardWindowSelection, error)
}

// WalkForwardWindowSelectionPreflight integrity-reads one immutable selection
// for the exact schedule/window reference before any market-data resolver or
// strategy executor is allowed to run. It is a gate, not an execution worker.
type WalkForwardWindowSelectionPreflight struct {
	selections walkForwardWindowSelectionReader
}

func NewWalkForwardWindowSelectionPreflight(selections walkForwardWindowSelectionReader) (*WalkForwardWindowSelectionPreflight, error) {
	if selections == nil {
		return nil, errors.New("walk-forward window-selection reader is required")
	}
	return &WalkForwardWindowSelectionPreflight{selections: selections}, nil
}

func (p *WalkForwardWindowSelectionPreflight) Load(ctx context.Context, experimentID, scheduleFingerprint, windowID string) (domainExperiment.WalkForwardWindowSelection, error) {
	if p == nil || p.selections == nil {
		return domainExperiment.WalkForwardWindowSelection{}, errors.New("walk-forward window-selection preflight is not initialized")
	}
	artifact, err := p.selections.Get(ctx, experimentID, scheduleFingerprint, windowID)
	if err != nil {
		return domainExperiment.WalkForwardWindowSelection{}, fmt.Errorf("integrity-read persisted walk-forward window selection: %w", err)
	}
	if artifact.ScheduleFingerprint != scheduleFingerprint || artifact.WindowID != windowID {
		return domainExperiment.WalkForwardWindowSelection{}, fmt.Errorf("%w: persisted artifact does not match requested schedule/window", ErrInvalidWalkForwardWindowSelectionReference)
	}
	return artifact, nil
}

// Run invokes downstream work only after Load has verified the exact immutable
// selection reference. The callback is intentionally not invoked on any
// repository, integrity, or identity failure.
func (p *WalkForwardWindowSelectionPreflight) Run(ctx context.Context, experimentID, scheduleFingerprint, windowID string, run func(context.Context, domainExperiment.WalkForwardWindowSelection) error) error {
	if run == nil {
		return errors.New("walk-forward window-selection execution callback is required")
	}
	artifact, err := p.Load(ctx, experimentID, scheduleFingerprint, windowID)
	if err != nil {
		return err
	}
	return run(ctx, artifact)
}
