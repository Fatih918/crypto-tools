package database

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
	"github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/strategy"
	"github.com/jackc/pgx/v5"
)

// ResolveSensitivityTrialLineage rebuilds the complete sensitivity candidate
// family from immutable plans, dispatch attempts, execution events, run
// bindings, and integrity-verified M13 results. Missing or non-terminal
// candidates remain unresolved; they are never dropped from the denominator.
func (r *ExperimentResearchTrialLineageRepository) ResolveSensitivityTrialLineage(
	ctx context.Context, experimentID string, definition strategy.Definition,
) (experiment.SensitivityTrialLineage, error) {
	if r == nil || r.db == nil || strings.TrimSpace(experimentID) != experimentID || experimentID == "" {
		return experiment.SensitivityTrialLineage{}, ErrInvalidExperimentRecord
	}
	parent, err := r.plans.Get(ctx, experimentID)
	if err != nil {
		return experiment.SensitivityTrialLineage{}, fmt.Errorf("resolve immutable parent experiment: %w", err)
	}
	queryDB, ok := r.db.(interface {
		Query(context.Context, string, ...any) (pgx.Rows, error)
	})
	if !ok {
		return experiment.SensitivityTrialLineage{}, errors.New("sensitivity lineage database does not support row queries")
	}
	rows, err := queryDB.Query(ctx, `SELECT sensitivity_fingerprint,candidate_count,plan_sha256
		FROM cip.experiment_parameter_sensitivity_plans WHERE experiment_id=$1
		ORDER BY sensitivity_fingerprint`, experimentID)
	if err != nil {
		return experiment.SensitivityTrialLineage{}, fmt.Errorf("query sensitivity plan inventory: %w", err)
	}
	type source struct {
		fingerprint string
		count       int
		digest      string
	}
	sources := make([]source, 0)
	for rows.Next() {
		var item source
		if err := rows.Scan(&item.fingerprint, &item.count, &item.digest); err != nil {
			rows.Close()
			return experiment.SensitivityTrialLineage{}, fmt.Errorf("scan sensitivity plan inventory: %w", err)
		}
		if !isLowercaseSHA256(item.fingerprint) || !isLowercaseSHA256(item.digest) || item.count < 1 {
			rows.Close()
			return experiment.SensitivityTrialLineage{}, fmt.Errorf("%w: invalid sensitivity plan inventory", ErrInvalidSensitivityRecord)
		}
		sources = append(sources, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return experiment.SensitivityTrialLineage{}, fmt.Errorf("iterate sensitivity plan inventory: %w", err)
	}
	rows.Close()
	if len(sources) != 1 {
		return experiment.SensitivityTrialLineage{}, fmt.Errorf("%w: sensitivity lineage requires exactly one immutable plan; found %d", ErrInvalidSensitivityRecord, len(sources))
	}
	sensitivityRepo, err := NewExperimentParameterSensitivityRepository(r.db)
	if err != nil {
		return experiment.SensitivityTrialLineage{}, err
	}
	sensitivity, err := sensitivityRepo.Get(ctx, experimentID, sources[0].fingerprint, definition)
	if err != nil {
		return experiment.SensitivityTrialLineage{}, fmt.Errorf("integrity-verify sensitivity plan and candidates: %w", err)
	}
	if len(sensitivity.Candidates) != sources[0].count {
		return experiment.SensitivityTrialLineage{}, fmt.Errorf("%w: verified candidate count differs from plan inventory", ErrInvalidSensitivityRecord)
	}
	executions, err := NewExperimentParameterSensitivityExecutionRepository(r.db)
	if err != nil {
		return experiment.SensitivityTrialLineage{}, err
	}
	runDB, ok := r.db.(backtestRunDB)
	if !ok {
		return experiment.SensitivityTrialLineage{}, errors.New("sensitivity lineage database does not support backtest run operations")
	}
	results, err := NewBacktestResultRepository(runDB)
	if err != nil {
		return experiment.SensitivityTrialLineage{}, err
	}
	runs, err := NewBacktestRunRepository(runDB)
	if err != nil {
		return experiment.SensitivityTrialLineage{}, err
	}

	candidates := make([]experiment.SensitivityTrialCandidateEvidence, 0, len(sensitivity.Candidates))
	for _, candidate := range sensitivity.Candidates {
		evidence := experiment.SensitivityTrialCandidateEvidence{CandidateID: candidate.ID, Outcome: experiment.SensitivityTrialUnresolved}
		manifest, manifestErr := executions.GetManifest(ctx, experimentID, sensitivity.Fingerprint, candidate.ID, sensitivity, parent)
		if errors.Is(manifestErr, ErrSensitivityPlanNotFound) {
			candidates = append(candidates, evidence)
			continue
		}
		if manifestErr != nil {
			return experiment.SensitivityTrialLineage{}, fmt.Errorf("verify candidate %s execution manifest: %w", candidate.ID, manifestErr)
		}
		attempts, attemptErr := readSensitivityDispatchAttempts(ctx, queryDB, experimentID, sensitivity.Fingerprint, candidate.ID)
		if attemptErr != nil {
			return experiment.SensitivityTrialLineage{}, fmt.Errorf("verify candidate %s dispatch history: %w", candidate.ID, attemptErr)
		}
		events, eventErr := readSensitivityExecutionEvents(ctx, queryDB, experimentID, sensitivity.Fingerprint, candidate.ID, manifest.ExecutionID)
		if eventErr != nil {
			return experiment.SensitivityTrialLineage{}, fmt.Errorf("verify candidate %s execution history: %w", candidate.ID, eventErr)
		}
		if len(events) == 0 {
			if len(attempts) > 0 {
				evidence.LifecycleFingerprint, err = researchLineageDigest(struct {
					Manifest string `json:"manifest"`
					Attempts any    `json:"attempts"`
				}{manifest.Fingerprint, attempts})
				if err != nil {
					return experiment.SensitivityTrialLineage{}, err
				}
			}
			candidates = append(candidates, evidence)
			continue
		}
		for _, event := range events {
			matched := false
			for _, attempt := range attempts {
				if attempt.jobID == event.JobID && attempt.outcome == "accepted" {
					matched = true
					break
				}
			}
			if !matched {
				return experiment.SensitivityTrialLineage{}, fmt.Errorf("%w: candidate %s event references no accepted dispatch attempt", ErrInvalidSensitivityRecord, candidate.ID)
			}
		}
		var boundJobID, runID, inputFingerprint string
		err = r.db.QueryRow(ctx, `SELECT job_id::text,run_id,input_fingerprint FROM cip.experiment_parameter_sensitivity_execution_runs
			WHERE experiment_id=$1 AND sensitivity_fingerprint=$2 AND candidate_id=$3 AND execution_id=$4`,
			experimentID, sensitivity.Fingerprint, candidate.ID, manifest.ExecutionID).Scan(&boundJobID, &runID, &inputFingerprint)
		if errors.Is(err, pgx.ErrNoRows) {
			return experiment.SensitivityTrialLineage{}, fmt.Errorf("%w: execution events exist without immutable M13 run binding", ErrInvalidSensitivityRecord)
		}
		if err != nil {
			return experiment.SensitivityTrialLineage{}, fmt.Errorf("read candidate run binding: %w", err)
		}
		if boundJobID == "" || runID == "" || inputFingerprint != manifest.InputFingerprint {
			return experiment.SensitivityTrialLineage{}, fmt.Errorf("%w: candidate run binding differs from immutable manifest", ErrInvalidSensitivityRecord)
		}
		for _, event := range events {
			if event.JobID != boundJobID || event.RunID != runID {
				return experiment.SensitivityTrialLineage{}, fmt.Errorf("%w: candidate event job/run differs from immutable binding", ErrInvalidSensitivityRecord)
			}
		}
		lifecycle, err := researchLineageDigest(struct {
			Manifest         string `json:"manifest"`
			Attempts         any    `json:"attempts"`
			Events           any    `json:"events"`
			RunID            string `json:"run_id"`
			InputFingerprint string `json:"input_fingerprint"`
		}{manifest.Fingerprint, attempts, events, runID, inputFingerprint})
		if err != nil {
			return experiment.SensitivityTrialLineage{}, err
		}
		evidence.LifecycleFingerprint = lifecycle
		latest := events[len(events)-1]
		switch latest.EventType {
		case "succeeded":
			run, runErr := runs.Get(ctx, runID)
			if runErr != nil {
				return experiment.SensitivityTrialLineage{}, fmt.Errorf("verify successful candidate M13 run: %w", runErr)
			}
			if run.Status != backtest.BacktestRunSucceeded || run.InputFingerprint != manifest.InputFingerprint {
				return experiment.SensitivityTrialLineage{}, fmt.Errorf("%w: successful candidate run is not bound to the expected successful M13 input", ErrInvalidSensitivityRecord)
			}
			simulation, _, resultFingerprint, resultErr := results.GetWithFingerprint(ctx, runID)
			if resultErr != nil {
				return experiment.SensitivityTrialLineage{}, fmt.Errorf("integrity-verify candidate M13 result: %w", resultErr)
			}
			if simulation.RunID != runID || simulation.DatasetFingerprint != sensitivity.DatasetFingerprint {
				return experiment.SensitivityTrialLineage{}, fmt.Errorf("%w: candidate M13 result identity mismatch", ErrInvalidSensitivityRecord)
			}
			evidence.Outcome = experiment.SensitivityTrialSuccessful
			evidence.ResultFingerprint = resultFingerprint
		case "failed", "cancelled":
			run, runErr := runs.Get(ctx, runID)
			if runErr != nil {
				return experiment.SensitivityTrialLineage{}, fmt.Errorf("verify terminal failed candidate M13 run: %w", runErr)
			}
			expectedStatus := backtest.BacktestRunFailed
			if latest.EventType == "cancelled" {
				expectedStatus = backtest.BacktestRunCancelled
			}
			if run.Status != expectedStatus || run.InputFingerprint != manifest.InputFingerprint {
				return experiment.SensitivityTrialLineage{}, fmt.Errorf("%w: terminal candidate lifecycle differs from M13 run state", ErrInvalidSensitivityRecord)
			}
			evidence.Outcome = experiment.SensitivityTrialFailed
		default:
			// started and retry_scheduled are intentionally unresolved.
		}
		candidates = append(candidates, evidence)
	}
	lineage, err := experiment.BuildSensitivityTrialLineage(sensitivity.Fingerprint, candidates)
	if err != nil {
		return experiment.SensitivityTrialLineage{}, fmt.Errorf("build verified sensitivity trial lineage: %w", err)
	}
	return lineage, nil
}

type sensitivityDispatchAttemptEvidence struct {
	Number     int       `json:"number"`
	Outcome    string    `json:"outcome"`
	JobID      string    `json:"job_id,omitempty"`
	ErrorCode  string    `json:"error_code,omitempty"`
	OccurredAt time.Time `json:"occurred_at"`
	jobID      string
	outcome    string
}

func readSensitivityDispatchAttempts(ctx context.Context, db interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, experimentID, fingerprint, candidateID string) ([]sensitivityDispatchAttemptEvidence, error) {
	rows, err := db.Query(ctx, `SELECT attempt_number,outcome,COALESCE(job_id::text,''),COALESCE(error_code,''),occurred_at,attempt_payload::text,attempt_sha256
		FROM cip.experiment_parameter_sensitivity_execution_attempts
		WHERE experiment_id=$1 AND sensitivity_fingerprint=$2 AND candidate_id=$3 ORDER BY attempt_number`, experimentID, fingerprint, candidateID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]sensitivityDispatchAttemptEvidence, 0)
	for rows.Next() {
		var item sensitivityDispatchAttemptEvidence
		var payload, digest string
		if err := rows.Scan(&item.Number, &item.Outcome, &item.JobID, &item.ErrorCode, &item.OccurredAt, &payload, &digest); err != nil {
			return nil, err
		}
		if item.Number != len(out)+1 || (item.Outcome != "accepted" && item.Outcome != "failed") {
			return nil, fmt.Errorf("%w: non-contiguous or invalid dispatch attempt", ErrInvalidSensitivityRecord)
		}
		if sensitivityDigest(payload) != digest {
			return nil, fmt.Errorf("%w: dispatch attempt digest mismatch", ErrInvalidSensitivityRecord)
		}
		var decoded map[string]any
		if err := json.Unmarshal([]byte(payload), &decoded); err != nil {
			return nil, err
		}
		if decoded["attempt_number"] != float64(item.Number) || decoded["outcome"] != item.Outcome || decoded["job_id"] != item.JobID || decoded["error_code"] != item.ErrorCode {
			return nil, fmt.Errorf("%w: dispatch attempt columns differ from payload", ErrInvalidSensitivityRecord)
		}
		if (item.Outcome == "accepted" && item.JobID == "") || (item.Outcome == "failed" && (item.JobID != "" || item.ErrorCode == "")) {
			return nil, fmt.Errorf("%w: dispatch attempt job/error binding is invalid", ErrInvalidSensitivityRecord)
		}
		item.jobID, item.outcome = item.JobID, item.Outcome
		item.OccurredAt = item.OccurredAt.UTC()
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

type sensitivityExecutionEventEvidence struct {
	EventID      int64     `json:"event_id"`
	ExecutionID  string    `json:"execution_id"`
	JobID        string    `json:"job_id"`
	RunID        string    `json:"run_id"`
	QueueAttempt int       `json:"queue_attempt"`
	EventType    string    `json:"event_type"`
	ErrorCode    string    `json:"error_code,omitempty"`
	OccurredAt   time.Time `json:"occurred_at"`
}

func readSensitivityExecutionEvents(ctx context.Context, db interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, experimentID, fingerprint, candidateID, executionID string) ([]sensitivityExecutionEventEvidence, error) {
	rows, err := db.Query(ctx, `SELECT event_id,execution_id,job_id::text,run_id,queue_attempt,event_type,COALESCE(error_code,''),occurred_at
		FROM cip.experiment_parameter_sensitivity_execution_events
		WHERE experiment_id=$1 AND sensitivity_fingerprint=$2 AND candidate_id=$3 ORDER BY event_id`, experimentID, fingerprint, candidateID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]sensitivityExecutionEventEvidence, 0)
	for rows.Next() {
		var item sensitivityExecutionEventEvidence
		if err := rows.Scan(&item.EventID, &item.ExecutionID, &item.JobID, &item.RunID, &item.QueueAttempt, &item.EventType, &item.ErrorCode, &item.OccurredAt); err != nil {
			return nil, err
		}
		if item.EventID <= 0 || item.ExecutionID != executionID || item.JobID == "" || item.RunID == "" || item.QueueAttempt < 1 ||
			(item.EventType != "started" && item.EventType != "retry_scheduled" && item.EventType != "succeeded" && item.EventType != "failed" && item.EventType != "cancelled") {
			return nil, fmt.Errorf("%w: invalid execution event", ErrInvalidSensitivityRecord)
		}
		item.OccurredAt = item.OccurredAt.UTC()
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
