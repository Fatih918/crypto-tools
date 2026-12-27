package experiment

import (
	"fmt"
	"sort"
	"time"
)

// WalkForwardWindowReconciliationState is a derived read-model state. It is
// never persisted and cannot authorize execution.
type WalkForwardWindowReconciliationState string

const (
	WalkForwardSelectionPending       WalkForwardWindowReconciliationState = "selection_pending"
	WalkForwardExecutionNotDispatched WalkForwardWindowReconciliationState = "execution_not_dispatched"
	WalkForwardQueued                 WalkForwardWindowReconciliationState = "queued"
	WalkForwardRunning                WalkForwardWindowReconciliationState = "running"
	WalkForwardSucceeded              WalkForwardWindowReconciliationState = "succeeded"
	WalkForwardFailed                 WalkForwardWindowReconciliationState = "failed"
	WalkForwardCancelled              WalkForwardWindowReconciliationState = "cancelled"
	WalkForwardIntegrityError         WalkForwardWindowReconciliationState = "integrity_error"
	WalkForwardSkipped                WalkForwardWindowReconciliationState = "skipped"
)

// WalkForwardWindowLifecycleRecord associates an append-only event with its
// immutable execution identity for reconciliation.
type WalkForwardWindowLifecycleRecord struct {
	ExecutionID string
	Event       WalkForwardWindowTestExecutionEvent
}

// WalkForwardWindowEvidenceManifest is the normalized identity extracted from
// a manifest only after the database evidence repository verifies its digest.
type WalkForwardWindowEvidenceManifest struct {
	ExecutionID          string
	ExperimentID         string
	ScheduleFingerprint  string
	WindowID             string
	SelectionFingerprint string
	BacktestRunID        string
	InputFingerprint     string
	ResultFingerprint    string
	SchemaVersion        int
	SHA256               string
}

// WalkForwardWindowReconciliation is one canonical schedule entry.
type WalkForwardWindowReconciliation struct {
	WindowID        string                               `json:"window_id,omitempty"`
	WindowIndex     int                                  `json:"window_index"`
	Skipped         bool                                 `json:"skipped,omitempty"`
	SkipReason      string                               `json:"skip_reason,omitempty"`
	State           WalkForwardWindowReconciliationState `json:"state"`
	ExecutionID     string                               `json:"execution_id,omitempty"`
	SelectionHash   string                               `json:"selection_fingerprint,omitempty"`
	ResultHash      string                               `json:"result_fingerprint,omitempty"`
	LatestEvent     string                               `json:"latest_event,omitempty"`
	UpdatedAt       time.Time                            `json:"updated_at,omitempty"`
	IntegrityDetail string                               `json:"integrity_detail,omitempty"`
}

// WalkForwardScheduleReconciliation is deterministic for identical verified
// inputs. Counts include executable windows only; skipped windows are separate.
type WalkForwardScheduleReconciliation struct {
	ExperimentID        string                                       `json:"experiment_id"`
	ScheduleFingerprint string                                       `json:"schedule_fingerprint"`
	ExecutableCount     int                                          `json:"executable_count"`
	SkippedCount        int                                          `json:"skipped_count"`
	Counts              map[WalkForwardWindowReconciliationState]int `json:"counts"`
	Windows             []WalkForwardWindowReconciliation            `json:"windows"`
}

// ReconcileWalkForwardSchedule derives schedule-wide status from immutable
// artifacts. Callers must obtain selections, executions, and evidence through
// their integrity-verifying repositories before invoking this function.
func ReconcileWalkForwardSchedule(
	experimentID string,
	schedule WalkForwardSchedule,
	selections []WalkForwardWindowSelection,
	executions []WalkForwardWindowTestExecution,
	lifecycle []WalkForwardWindowLifecycleRecord,
	evidence []WalkForwardWindowEvidenceManifest,
) (WalkForwardScheduleReconciliation, error) {
	if experimentID == "" {
		return WalkForwardScheduleReconciliation{}, fmt.Errorf("%w: experiment ID is required", ErrInvalidExperiment)
	}
	if err := ValidateWalkForwardSchedule(schedule); err != nil {
		return WalkForwardScheduleReconciliation{}, fmt.Errorf("%w: canonical schedule: %v", ErrInvalidExperiment, err)
	}

	windows := make(map[string]WalkForwardWindow, len(schedule.Windows))
	for _, window := range schedule.Windows {
		if _, exists := windows[window.ID]; exists {
			return WalkForwardScheduleReconciliation{}, fmt.Errorf("%w: duplicate canonical window ID %s", ErrInvalidExperiment, window.ID)
		}
		windows[window.ID] = window
	}
	selectionByWindow := make(map[string]WalkForwardWindowSelection, len(selections))
	for _, selection := range selections {
		if _, ok := windows[selection.WindowID]; !ok || selection.ScheduleFingerprint != schedule.Fingerprint {
			return WalkForwardScheduleReconciliation{}, fmt.Errorf("%w: orphan or foreign-schedule selection %s", ErrInvalidExperiment, selection.WindowID)
		}
		if _, exists := selectionByWindow[selection.WindowID]; exists {
			return WalkForwardScheduleReconciliation{}, fmt.Errorf("%w: duplicate selection for window %s", ErrInvalidExperiment, selection.WindowID)
		}
		if selection.Fingerprint == "" || !isLowerSHA256(selection.Fingerprint) || selection.WindowIndex != windows[selection.WindowID].Index || selection.Identity != schedule.Identity {
			return WalkForwardScheduleReconciliation{}, fmt.Errorf("%w: invalid selection fingerprint for window %s", ErrInvalidExperiment, selection.WindowID)
		}
		selectionByWindow[selection.WindowID] = selection
	}
	executionByWindow := make(map[string]WalkForwardWindowTestExecution, len(executions))
	executionToWindow := make(map[string]string, len(executions))
	for _, execution := range executions {
		window, ok := windows[execution.WindowID]
		if !ok || execution.ExperimentID != experimentID || execution.ScheduleFingerprint != schedule.Fingerprint {
			return WalkForwardScheduleReconciliation{}, fmt.Errorf("%w: orphan or foreign execution %s", ErrInvalidExperiment, execution.ID)
		}
		if _, exists := executionByWindow[execution.WindowID]; exists {
			return WalkForwardScheduleReconciliation{}, fmt.Errorf("%w: duplicate execution for window %s", ErrInvalidExperiment, execution.WindowID)
		}
		selection, selected := selectionByWindow[execution.WindowID]
		if !selected || execution.SelectionFingerprint != selection.Fingerprint ||
			execution.WindowIndex != window.Index || execution.WindowRange != window.Range ||
			execution.DatasetFingerprint != schedule.Identity.DatasetFingerprint ||
			execution.StrategyFingerprint != schedule.Identity.StrategyFingerprint ||
			execution.EngineVersion != schedule.Identity.EngineVersion ||
			execution.MetricVersion != schedule.Identity.MetricVersion ||
			execution.ExecutionCostFingerprint != schedule.Identity.ExecutionCostFingerprint ||
			execution.SplitFingerprint != window.Split.Fingerprint ||
			execution.LeakageSafeSplitFingerprint != window.LeakageSafeSplit.Fingerprint ||
			execution.TestRange != window.LeakageSafeSplit.Partitions[2].UsableRange ||
			execution.CandleCount != window.LeakageSafeSplit.Partitions[2].CandleCount ||
			!isLowerSHA256(execution.PlanFingerprint) ||
			execution.InputFingerprint == "" || !isLowerSHA256(execution.InputFingerprint) ||
			execution.ID == "" || execution.Fingerprint == "" || !isLowerSHA256(execution.Fingerprint) {
			return WalkForwardScheduleReconciliation{}, fmt.Errorf("%w: execution %s differs from canonical window or selection", ErrInvalidExperiment)
		}
		expectedFingerprint, err := fingerprintWalkForwardWindowTestExecution(execution)
		if err != nil || expectedFingerprint != execution.Fingerprint || execution.ID != "walk_forward_test_"+expectedFingerprint {
			return WalkForwardScheduleReconciliation{}, fmt.Errorf("%w: execution %s fingerprint mismatch", ErrInvalidExperiment, execution.ID)
		}
		if _, exists := executionToWindow[execution.ID]; exists {
			return WalkForwardScheduleReconciliation{}, fmt.Errorf("%w: duplicate execution ID %s", ErrInvalidExperiment, execution.ID)
		}
		executionByWindow[execution.WindowID] = execution
		executionToWindow[execution.ID] = execution.WindowID
	}
	eventsByExecution := make(map[string][]WalkForwardWindowTestExecutionEvent, len(executions))
	for _, record := range lifecycle {
		if _, ok := executionToWindow[record.ExecutionID]; !ok {
			return WalkForwardScheduleReconciliation{}, fmt.Errorf("%w: orphan lifecycle event for execution %s", ErrInvalidExperiment, record.ExecutionID)
		}
		eventsByExecution[record.ExecutionID] = append(eventsByExecution[record.ExecutionID], record.Event)
	}
	evidenceByExecution := make(map[string]WalkForwardWindowEvidenceManifest, len(evidence))
	for _, manifest := range evidence {
		windowID, ok := executionToWindow[manifest.ExecutionID]
		if !ok {
			return WalkForwardScheduleReconciliation{}, fmt.Errorf("%w: orphan evidence for execution %s", ErrInvalidExperiment, manifest.ExecutionID)
		}
		execution := executionByWindow[windowID]
		selection := selectionByWindow[windowID]
		if _, exists := evidenceByExecution[manifest.ExecutionID]; exists {
			return WalkForwardScheduleReconciliation{}, fmt.Errorf("%w: duplicate evidence for execution %s", ErrInvalidExperiment, manifest.ExecutionID)
		}
		if manifest.ExperimentID != experimentID || manifest.ScheduleFingerprint != schedule.Fingerprint ||
			manifest.WindowID != windowID || manifest.SelectionFingerprint != selection.Fingerprint ||
			manifest.BacktestRunID == "" ||
			manifest.InputFingerprint != execution.InputFingerprint ||
			!isLowerSHA256(manifest.ResultFingerprint) || !isLowerSHA256(manifest.SHA256) ||
			manifest.SchemaVersion <= 0 {
			return WalkForwardScheduleReconciliation{}, fmt.Errorf("%w: evidence identity mismatch for execution %s", ErrInvalidExperiment, manifest.ExecutionID)
		}
		evidenceByExecution[manifest.ExecutionID] = manifest
	}

	result := WalkForwardScheduleReconciliation{
		ExperimentID: experimentID, ScheduleFingerprint: schedule.Fingerprint,
		ExecutableCount: len(schedule.Windows), SkippedCount: len(schedule.Skipped),
		Counts:  make(map[WalkForwardWindowReconciliationState]int),
		Windows: make([]WalkForwardWindowReconciliation, 0, len(schedule.Windows)+len(schedule.Skipped)),
	}
	for _, window := range schedule.Windows {
		item := WalkForwardWindowReconciliation{
			WindowID: window.ID, WindowIndex: window.Index, State: WalkForwardSelectionPending,
		}
		selection, hasSelection := selectionByWindow[window.ID]
		if hasSelection {
			item.SelectionHash = selection.Fingerprint
			item.State = WalkForwardExecutionNotDispatched
		}
		execution, hasExecution := executionByWindow[window.ID]
		if hasExecution {
			item.ExecutionID = execution.ID
			events := eventsByExecution[execution.ID]
			if len(events) == 0 {
				item.State = WalkForwardIntegrityError
				item.IntegrityDetail = "execution has no lifecycle history"
				result.Counts[item.State]++
				result.Windows = append(result.Windows, item)
				continue
			}
			var previous *WalkForwardWindowTestExecutionEvent
			var lifecycleErr error
			for i := range events {
				if err := ValidateWalkForwardWindowTestExecutionEventTransition(previous, events[i]); err != nil {
					lifecycleErr = err
					break
				}
				current := events[i]
				previous = &current
			}
			if lifecycleErr != nil {
				item.State = WalkForwardIntegrityError
				item.IntegrityDetail = lifecycleErr.Error()
				result.Counts[item.State]++
				result.Windows = append(result.Windows, item)
				continue
			}
			latest := events[len(events)-1]
			item.LatestEvent, item.UpdatedAt = latest.Type, latest.OccurredAt
			switch latest.Type {
			case "queued":
				item.State = WalkForwardQueued
			case "running":
				item.State = WalkForwardRunning
			case "failed":
				item.State = WalkForwardFailed
			case "cancelled":
				item.State = WalkForwardCancelled
			case "succeeded":
				manifest, ok := evidenceByExecution[execution.ID]
				if !ok || manifest.ResultFingerprint != latest.ResultFingerprint ||
					manifest.BacktestRunID != latest.BacktestRunID {
					item.State = WalkForwardIntegrityError
					item.IntegrityDetail = "successful execution lacks matching immutable evidence"
				} else {
					item.State, item.ResultHash = WalkForwardSucceeded, manifest.ResultFingerprint
				}
			default:
				return WalkForwardScheduleReconciliation{}, fmt.Errorf("%w: unknown latest lifecycle state %q", ErrInvalidExperiment, latest.Type)
			}
			if latest.Type != "succeeded" {
				if _, hasEvidence := evidenceByExecution[execution.ID]; hasEvidence {
					item.State = WalkForwardIntegrityError
					item.IntegrityDetail = "non-successful execution has evidence"
				}
			}
		} else if hasSelection && len(eventsByExecution) > 0 {
			// Events for this window cannot exist without its execution identity;
			// orphan detection above rejects that case.
		}
		result.Counts[item.State]++
		result.Windows = append(result.Windows, item)
	}
	for _, skipped := range schedule.Skipped {
		result.Windows = append(result.Windows, WalkForwardWindowReconciliation{
			WindowIndex: skipped.Index, Skipped: true, SkipReason: skipped.Reason, State: WalkForwardSkipped,
		})
	}
	sort.Slice(result.Windows, func(i, j int) bool {
		return result.Windows[i].WindowIndex < result.Windows[j].WindowIndex
	})
	return result, nil
}
