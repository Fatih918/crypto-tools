package database

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
	"github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/jackc/pgx/v5"
)

// ExperimentResearchTrialLineageRepository resolves the persisted base
// selection artifact and inventories additional research candidate families.
// It deliberately reports unsupported families as missing instead of assuming
// that the absence of a reader means there were no trials.
type ExperimentResearchTrialLineageRepository struct {
	db         experimentDB
	plans      *ExperimentRepository
	selections *ExperimentSelectionRepository
}

func NewExperimentResearchTrialLineageRepository(db experimentDB) (*ExperimentResearchTrialLineageRepository, error) {
	if db == nil {
		return nil, errors.New("PostgreSQL database is required")
	}
	plans, err := NewExperimentRepository(db)
	if err != nil {
		return nil, err
	}
	selections, err := NewExperimentSelectionRepository(db)
	if err != nil {
		return nil, err
	}
	return &ExperimentResearchTrialLineageRepository{db: db, plans: plans, selections: selections}, nil
}

func (r *ExperimentResearchTrialLineageRepository) GetForProtocol(
	ctx context.Context, experimentID string, protocol experiment.ValidationProtocol,
) (experiment.MultipleTestingEvidence, error) {
	if r == nil || r.db == nil || r.plans == nil || r.selections == nil {
		return experiment.MultipleTestingEvidence{}, errors.New("research trial lineage repository is not initialized")
	}
	if err := protocol.Validate(); err != nil {
		return experiment.MultipleTestingEvidence{}, fmt.Errorf("%w: invalid validation protocol: %v", ErrInvalidValidationRecord, err)
	}
	plan, err := r.plans.Get(ctx, experimentID)
	if err != nil {
		return experiment.MultipleTestingEvidence{}, fmt.Errorf("resolve immutable experiment plan: %w", err)
	}
	baseFingerprint, err := backtest.FingerprintBacktestInput(plan.BaseInput)
	if err != nil || baseFingerprint != protocol.BaseInputFingerprint {
		return experiment.MultipleTestingEvidence{}, fmt.Errorf("%w: protocol base input differs from immutable experiment plan", ErrInvalidValidationRecord)
	}
	selection, selectionErr := r.selections.GetForPlan(ctx, experimentID, plan.Fingerprint)
	if selectionErr != nil && !errors.Is(selectionErr, ErrSelectionArtifactNotFound) {
		return experiment.MultipleTestingEvidence{}, fmt.Errorf("resolve unique integrity-verified base selection artifact: %w", selectionErr)
	}
	var selectionPtr *experiment.SelectionArtifact
	if selectionErr == nil {
		if selection.DatasetFingerprint != protocol.BaseInput.Dataset.Fingerprint {
			return experiment.MultipleTestingEvidence{}, fmt.Errorf("%w: selection artifact dataset differs from validation protocol", ErrInvalidValidationRecord)
		}
		selectionPtr = &selection
	}

	queryDB, ok := r.db.(interface {
		Query(context.Context, string, ...any) (pgx.Rows, error)
	})
	if !ok {
		return experiment.MultipleTestingEvidence{}, errors.New("research trial lineage database does not support row queries")
	}
	type baseTrialEventSource struct {
		EventID           int64     `json:"event_id"`
		TrialID           string    `json:"trial_id"`
		AttemptNumber     int       `json:"attempt_number"`
		EventType         string    `json:"event_type"`
		OccurredAt        time.Time `json:"occurred_at"`
		ErrorCode         string    `json:"error_code"`
		BacktestRunID     string    `json:"backtest_run_id"`
		ResultFingerprint string    `json:"result_fingerprint"`
	}
	eventRows, err := queryDB.Query(ctx, `SELECT e.event_id,t.trial_id,e.attempt_number,e.event_type,e.occurred_at,
		COALESCE(e.error_code,''),COALESCE(e.backtest_run_id,''),COALESCE(e.result_fingerprint,'')
		FROM cip.experiment_trials t
		JOIN cip.experiment_trial_events e ON e.trial_id=t.trial_id
		WHERE t.experiment_id=$1 ORDER BY t.ordinal,e.event_id`, experimentID)
	if err != nil {
		return experiment.MultipleTestingEvidence{}, fmt.Errorf("query base trial attempt history: %w", err)
	}
	baseTrialEvents := make([]baseTrialEventSource, 0)
	eventsByTrial := make(map[string]int)
	lastEventTypeByTrial := make(map[string]string)
	for eventRows.Next() {
		var event baseTrialEventSource
		if err := eventRows.Scan(&event.EventID, &event.TrialID, &event.AttemptNumber, &event.EventType, &event.OccurredAt,
			&event.ErrorCode, &event.BacktestRunID, &event.ResultFingerprint); err != nil {
			eventRows.Close()
			return experiment.MultipleTestingEvidence{}, fmt.Errorf("scan base trial attempt history: %w", err)
		}
		event.OccurredAt = event.OccurredAt.UTC()
		if event.EventID <= 0 || event.TrialID == "" || event.AttemptNumber < 0 ||
			(event.EventType != "queued" && event.EventType != "running" && event.EventType != "succeeded" &&
				event.EventType != "failed" && event.EventType != "rejected" && event.EventType != "cancelled") ||
			event.OccurredAt.IsZero() {
			eventRows.Close()
			return experiment.MultipleTestingEvidence{}, fmt.Errorf("%w: base trial event has invalid normalized fields", ErrInvalidExperimentRecord)
		}
		baseTrialEvents = append(baseTrialEvents, event)
		eventsByTrial[event.TrialID]++
		lastEventTypeByTrial[event.TrialID] = event.EventType
	}
	if err := eventRows.Err(); err != nil {
		eventRows.Close()
		return experiment.MultipleTestingEvidence{}, fmt.Errorf("iterate base trial attempt history: %w", err)
	}
	eventRows.Close()
	if len(eventsByTrial) != len(plan.Trials) {
		return experiment.MultipleTestingEvidence{}, fmt.Errorf("%w: persisted base trial event set does not cover exactly the immutable plan candidates", ErrInvalidExperimentRecord)
	}
	for _, trial := range plan.Trials {
		if eventsByTrial[trial.ID] == 0 {
			return experiment.MultipleTestingEvidence{}, fmt.Errorf("%w: base trial %s has no persisted lifecycle events", ErrInvalidExperimentRecord, trial.ID)
		}
	}
	if selectionPtr != nil {
		for _, candidate := range selectionPtr.Candidates {
			var terminalStatus experiment.TrialTerminalStatus
			switch lastEventTypeByTrial[candidate.TrialID] {
			case "succeeded":
				terminalStatus = experiment.TrialSucceeded
			case "failed", "rejected":
				terminalStatus = experiment.TrialFailed
			case "cancelled":
				terminalStatus = experiment.TrialCancelled
			default:
				return experiment.MultipleTestingEvidence{}, fmt.Errorf("%w: base trial %s has no terminal lifecycle event", ErrInvalidExperimentRecord, candidate.TrialID)
			}
			if terminalStatus != candidate.Status {
				return experiment.MultipleTestingEvidence{}, fmt.Errorf("%w: base trial %s selection status differs from lifecycle terminal event", ErrInvalidExperimentRecord, candidate.TrialID)
			}
		}
	}
	baseEventDigest, err := researchLineageDigest(baseTrialEvents)
	if err != nil {
		return experiment.MultipleTestingEvidence{}, err
	}
	type sensitivitySource struct {
		Fingerprint    string `json:"fingerprint"`
		CandidateCount int    `json:"candidate_count"`
		PlanDigest     string `json:"plan_digest"`
	}
	sensitivityRows, err := queryDB.Query(ctx, `SELECT sensitivity_fingerprint,candidate_count,plan_sha256
		FROM cip.experiment_parameter_sensitivity_plans WHERE experiment_id=$1
		ORDER BY sensitivity_fingerprint`, experimentID)
	if err != nil {
		return experiment.MultipleTestingEvidence{}, fmt.Errorf("query sensitivity source inventory: %w", err)
	}
	sensitivitySources := make([]sensitivitySource, 0)
	for sensitivityRows.Next() {
		var source sensitivitySource
		if err := sensitivityRows.Scan(&source.Fingerprint, &source.CandidateCount, &source.PlanDigest); err != nil {
			sensitivityRows.Close()
			return experiment.MultipleTestingEvidence{}, fmt.Errorf("scan sensitivity source inventory: %w", err)
		}
		if !isLowercaseSHA256(source.Fingerprint) || !isLowercaseSHA256(source.PlanDigest) || source.CandidateCount <= 0 {
			sensitivityRows.Close()
			return experiment.MultipleTestingEvidence{}, fmt.Errorf("%w: sensitivity source inventory contains invalid normalized fields", ErrInvalidSensitivityRecord)
		}
		sensitivitySources = append(sensitivitySources, source)
	}
	if err := sensitivityRows.Err(); err != nil {
		sensitivityRows.Close()
		return experiment.MultipleTestingEvidence{}, fmt.Errorf("iterate sensitivity source inventory: %w", err)
	}
	sensitivityRows.Close()

	type walkForwardSource struct {
		Fingerprint        string `json:"fingerprint"`
		WindowCount        int    `json:"window_count"`
		SkippedWindowCount int    `json:"skipped_window_count"`
	}
	walkRows, err := queryDB.Query(ctx, `SELECT schedule_fingerprint,window_count,skipped_window_count
		FROM cip.experiment_walk_forward_schedules WHERE experiment_id=$1
		ORDER BY schedule_fingerprint`, experimentID)
	if err != nil {
		return experiment.MultipleTestingEvidence{}, fmt.Errorf("query walk-forward source inventory: %w", err)
	}
	walkSources := make([]walkForwardSource, 0)
	for walkRows.Next() {
		var source walkForwardSource
		if err := walkRows.Scan(&source.Fingerprint, &source.WindowCount, &source.SkippedWindowCount); err != nil {
			walkRows.Close()
			return experiment.MultipleTestingEvidence{}, fmt.Errorf("scan walk-forward source inventory: %w", err)
		}
		if !isLowercaseSHA256(source.Fingerprint) || source.WindowCount < 0 || source.SkippedWindowCount < 0 {
			walkRows.Close()
			return experiment.MultipleTestingEvidence{}, fmt.Errorf("%w: walk-forward source inventory contains invalid normalized fields", ErrInvalidExperimentRecord)
		}
		walkSources = append(walkSources, source)
	}
	if err := walkRows.Err(); err != nil {
		walkRows.Close()
		return experiment.MultipleTestingEvidence{}, fmt.Errorf("iterate walk-forward source inventory: %w", err)
	}
	walkRows.Close()

	sensitivityDigest, err := researchLineageDigest(sensitivitySources)
	if err != nil {
		return experiment.MultipleTestingEvidence{}, err
	}
	walkDigest, err := researchLineageDigest(walkSources)
	if err != nil {
		return experiment.MultipleTestingEvidence{}, err
	}
	sourceFingerprints := map[string]string{
		"base_trial_attempt_events":       baseEventDigest,
		"parameter_sensitivity_inventory": sensitivityDigest,
		"walk_forward_inventory":          walkDigest,
	}
	missing := []string{"parameter_interactions"}
	if selectionPtr != nil {
		sourceFingerprints["base_experiment_trials"] = selectionPtr.Fingerprint
	}
	if len(sensitivitySources) > 0 {
		missing = append(missing, "parameter_sensitivity")
	}
	if len(walkSources) > 0 {
		missing = append(missing, "walk_forward")
	}
	evidence, err := experiment.BuildMultipleTestingEvidence(experimentID, protocol, selectionPtr, missing, sourceFingerprints)
	if err != nil {
		return experiment.MultipleTestingEvidence{}, fmt.Errorf("build source-bound multiple-testing evidence: %w", err)
	}
	return evidence, nil
}

func researchLineageDigest(value any) (string, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return "", fmt.Errorf("encode research lineage inventory: %w", err)
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}
