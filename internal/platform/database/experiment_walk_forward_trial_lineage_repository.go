package database

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Fatih918/crypto-tools/internal/backtest"
	"github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/jackc/pgx/v5"
)

// ResolveWalkForwardTrialLineage reconstructs every scheduled window from its
// immutable schedule, selection, execution, lifecycle, M13 run, and result
// evidence. Missing selections/executions remain explicit unresolved windows.
func (r *ExperimentResearchTrialLineageRepository) ResolveWalkForwardTrialLineage(
	ctx context.Context, experimentID string,
) (experiment.WalkForwardTrialLineage, error) {
	if r == nil || r.db == nil || strings.TrimSpace(experimentID) != experimentID || experimentID == "" {
		return experiment.WalkForwardTrialLineage{}, ErrInvalidExperimentRecord
	}
	plan, err := r.plans.Get(ctx, experimentID)
	if err != nil {
		return experiment.WalkForwardTrialLineage{}, fmt.Errorf("resolve immutable parent experiment plan: %w", err)
	}
	queryDB, ok := r.db.(interface {
		Query(context.Context, string, ...any) (pgx.Rows, error)
	})
	if !ok {
		return experiment.WalkForwardTrialLineage{}, errors.New("walk-forward lineage database does not support row queries")
	}
	rows, err := queryDB.Query(ctx, `SELECT schedule_fingerprint FROM cip.experiment_walk_forward_schedules
		WHERE experiment_id=$1 ORDER BY schedule_fingerprint`, experimentID)
	if err != nil {
		return experiment.WalkForwardTrialLineage{}, fmt.Errorf("query walk-forward schedule inventory: %w", err)
	}
	scheduleFingerprints := make([]string, 0)
	for rows.Next() {
		var fingerprint string
		if err := rows.Scan(&fingerprint); err != nil {
			rows.Close()
			return experiment.WalkForwardTrialLineage{}, fmt.Errorf("scan walk-forward schedule inventory: %w", err)
		}
		if !isLowercaseSHA256(fingerprint) {
			rows.Close()
			return experiment.WalkForwardTrialLineage{}, fmt.Errorf("%w: invalid walk-forward schedule fingerprint", ErrInvalidExperimentRecord)
		}
		scheduleFingerprints = append(scheduleFingerprints, fingerprint)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return experiment.WalkForwardTrialLineage{}, fmt.Errorf("iterate walk-forward schedule inventory: %w", err)
	}
	rows.Close()

	schedules, err := NewExperimentWalkForwardScheduleRepository(r.db)
	if err != nil {
		return experiment.WalkForwardTrialLineage{}, err
	}
	selections, err := NewExperimentWalkForwardWindowSelectionRepository(r.db)
	if err != nil {
		return experiment.WalkForwardTrialLineage{}, err
	}
	executions, err := NewExperimentWalkForwardWindowTestExecutionRepository(r.db)
	if err != nil {
		return experiment.WalkForwardTrialLineage{}, err
	}
	evidence, err := NewExperimentWalkForwardWindowTestEvidenceRepository(r.db)
	if err != nil {
		return experiment.WalkForwardTrialLineage{}, err
	}
	runDB, ok := r.db.(backtestRunDB)
	if !ok {
		return experiment.WalkForwardTrialLineage{}, errors.New("walk-forward lineage database does not support M13 run operations")
	}
	runs, err := NewBacktestRunRepository(runDB)
	if err != nil {
		return experiment.WalkForwardTrialLineage{}, err
	}
	results, err := NewBacktestResultRepository(runDB)
	if err != nil {
		return experiment.WalkForwardTrialLineage{}, err
	}

	candidates := make([]experiment.WalkForwardTrialCandidate, 0)
	for _, scheduleFingerprint := range scheduleFingerprints {
		schedule, getErr := schedules.Get(ctx, experimentID, scheduleFingerprint)
		if getErr != nil {
			return experiment.WalkForwardTrialLineage{}, fmt.Errorf("integrity-read walk-forward schedule %s: %w", scheduleFingerprint, getErr)
		}
		executionRows, queryErr := queryDB.Query(ctx, `SELECT window_id,execution_id
			FROM cip.experiment_walk_forward_window_test_executions
			WHERE experiment_id=$1 AND schedule_fingerprint=$2 ORDER BY window_index`, experimentID, scheduleFingerprint)
		if queryErr != nil {
			return experiment.WalkForwardTrialLineage{}, fmt.Errorf("query walk-forward executions for schedule %s: %w", scheduleFingerprint, queryErr)
		}
		executionByWindow := make(map[string]string)
		for executionRows.Next() {
			var windowID, executionID string
			if err := executionRows.Scan(&windowID, &executionID); err != nil {
				executionRows.Close()
				return experiment.WalkForwardTrialLineage{}, fmt.Errorf("scan walk-forward execution inventory: %w", err)
			}
			if windowID == "" || executionID == "" {
				executionRows.Close()
				return experiment.WalkForwardTrialLineage{}, fmt.Errorf("%w: empty walk-forward execution reference", ErrInvalidExperimentRecord)
			}
			if _, exists := executionByWindow[windowID]; exists {
				executionRows.Close()
				return experiment.WalkForwardTrialLineage{}, fmt.Errorf("%w: duplicate execution for walk-forward window", ErrInvalidExperimentRecord)
			}
			executionByWindow[windowID] = executionID
		}
		if err := executionRows.Err(); err != nil {
			executionRows.Close()
			return experiment.WalkForwardTrialLineage{}, fmt.Errorf("iterate walk-forward execution inventory: %w", err)
		}
		executionRows.Close()

		windowIDs := make(map[string]struct{}, len(schedule.Windows))
		for _, window := range schedule.Windows {
			windowIDs[window.ID] = struct{}{}
		}
		for windowID := range executionByWindow {
			if _, exists := windowIDs[windowID]; !exists {
				return experiment.WalkForwardTrialLineage{}, fmt.Errorf("%w: execution references a window outside its immutable schedule", ErrInvalidExperimentRecord)
			}
		}

		for _, window := range schedule.Windows {
			candidate := experiment.WalkForwardTrialCandidate{
				CandidateID:         scheduleFingerprint + ":" + window.ID,
				ScheduleFingerprint: scheduleFingerprint,
				WindowID:            window.ID,
			}
			selection, selectionErr := selections.Get(ctx, experimentID, scheduleFingerprint, window.ID)
			if selectionErr != nil && !errors.Is(selectionErr, ErrWalkForwardWindowSelectionNotFound) {
				return experiment.WalkForwardTrialLineage{}, fmt.Errorf("integrity-read selection for window %s: %w", window.ID, selectionErr)
			}
			if selectionErr == nil {
				candidate.SelectionFingerprint = selection.Fingerprint
			}
			executionID := executionByWindow[window.ID]
			if executionID == "" {
				candidates = append(candidates, candidate)
				continue
			}
			execution, executionErr := executions.Get(ctx, experimentID, scheduleFingerprint, executionID)
			if executionErr != nil {
				return experiment.WalkForwardTrialLineage{}, fmt.Errorf("integrity-read execution %s: %w", executionID, executionErr)
			}
			if selectionErr != nil || execution.SelectionFingerprint != selection.Fingerprint {
				return experiment.WalkForwardTrialLineage{}, fmt.Errorf("%w: execution exists without its exact immutable window selection", ErrInvalidExperimentRecord)
			}
			candidate.ExecutionFingerprint = execution.Fingerprint
			candidate.InputFingerprint = execution.InputFingerprint
			events, eventErr := executions.ListEvents(ctx, executionID)
			if errors.Is(eventErr, ErrWalkForwardWindowTestExecutionNotFound) {
				candidates = append(candidates, candidate)
				continue
			}
			if eventErr != nil {
				return experiment.WalkForwardTrialLineage{}, fmt.Errorf("verify lifecycle for execution %s: %w", executionID, eventErr)
			}
			for _, event := range events {
				if event.Type == "queued" {
					continue
				}
				run, runErr := runs.Get(ctx, event.BacktestRunID)
				if runErr != nil {
					return experiment.WalkForwardTrialLineage{}, fmt.Errorf("verify M13 run for execution %s attempt %d: %w", executionID, event.AttemptNumber, runErr)
				}
				if run.InputFingerprint != execution.InputFingerprint {
					return experiment.WalkForwardTrialLineage{}, fmt.Errorf("%w: walk-forward lifecycle run input differs from immutable execution", ErrInvalidExperimentRecord)
				}
				attempt := experiment.ResearchTrialAttempt{
					Sequence:         len(candidate.Attempts) + 1,
					AttemptNumber:    event.AttemptNumber,
					BacktestRunID:    event.BacktestRunID,
					InputFingerprint: execution.InputFingerprint,
					OccurredAt:       event.OccurredAt.UTC(),
					ErrorCode:        event.ErrorCode,
				}
				switch event.Type {
				case "running":
					// A run manifest exposes its current terminal state, not the
					// historical state at this event timestamp. Its immutable
					// started timestamp plus the append-only execution event chain
					// establish that this run actually entered execution.
					if run.StartedAt == nil {
						return experiment.WalkForwardTrialLineage{}, fmt.Errorf("%w: running lifecycle event has no M13 started timestamp", ErrInvalidExperimentRecord)
					}
					attempt.Outcome = experiment.ResearchTrialStarted
				case "succeeded":
					if run.Status != backtest.BacktestRunSucceeded {
						return experiment.WalkForwardTrialLineage{}, fmt.Errorf("%w: succeeded lifecycle event differs from M13 run status", ErrInvalidExperimentRecord)
					}
					simulation, _, resultFingerprint, resultErr := results.GetWithFingerprint(ctx, event.BacktestRunID)
					if resultErr != nil {
						return experiment.WalkForwardTrialLineage{}, fmt.Errorf("integrity-verify M13 result for execution %s: %w", executionID, resultErr)
					}
					if simulation.RunID != event.BacktestRunID || simulation.DatasetFingerprint != execution.DatasetFingerprint {
						return experiment.WalkForwardTrialLineage{}, fmt.Errorf("%w: successful walk-forward M13 result identity mismatch", ErrInvalidExperimentRecord)
					}
					manifest, manifestErr := evidence.Get(ctx, executionID)
					if manifestErr != nil {
						return experiment.WalkForwardTrialLineage{}, fmt.Errorf("integrity-read successful walk-forward evidence %s: %w", executionID, manifestErr)
					}
					if manifest.ExperimentID != experimentID || manifest.ScheduleFingerprint != scheduleFingerprint ||
						manifest.WindowID != window.ID || manifest.SelectionFingerprint != selection.Fingerprint ||
						manifest.BacktestRunID != event.BacktestRunID || manifest.InputFingerprint != execution.InputFingerprint ||
						manifest.ResultFingerprint != resultFingerprint || event.ResultFingerprint != resultFingerprint {
						return experiment.WalkForwardTrialLineage{}, fmt.Errorf("%w: successful walk-forward evidence differs from immutable execution or M13 result", ErrInvalidExperimentRecord)
					}
					attempt.Outcome = experiment.ResearchTrialSucceeded
					attempt.ResultFingerprint = resultFingerprint
				case "failed":
					if run.Status != backtest.BacktestRunFailed {
						return experiment.WalkForwardTrialLineage{}, fmt.Errorf("%w: failed lifecycle event differs from M13 run status", ErrInvalidExperimentRecord)
					}
					attempt.Outcome = experiment.ResearchTrialFailed
				case "cancelled":
					if run.Status != backtest.BacktestRunCancelled {
						return experiment.WalkForwardTrialLineage{}, fmt.Errorf("%w: cancelled lifecycle event differs from M13 run status", ErrInvalidExperimentRecord)
					}
					attempt.Outcome = experiment.ResearchTrialCancelled
				default:
					return experiment.WalkForwardTrialLineage{}, fmt.Errorf("%w: unsupported walk-forward lifecycle event %q", ErrInvalidExperimentRecord, event.Type)
				}
				candidate.Attempts = append(candidate.Attempts, attempt)
			}
			candidates = append(candidates, candidate)
		}
	}
	lineage, err := experiment.BuildWalkForwardTrialLineage(experimentID, plan.Fingerprint, candidates)
	if err != nil {
		return experiment.WalkForwardTrialLineage{}, fmt.Errorf("build verified walk-forward trial lineage: %w", err)
	}
	return lineage, nil
}
