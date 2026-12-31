package database

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"reflect"
	"strings"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
	"github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/jackc/pgx/v5"
)

var (
	ErrValidationReportNotFound = errors.New("validation report not found")
	ErrValidationReportConflict = errors.New("validation report conflicts with immutable persisted artifact")
	ErrInvalidValidationReport  = errors.New("invalid validation report artifact")
)

type ExperimentValidationReportRepository struct {
	db             experimentDB
	uncertainties  *ExperimentValidationUncertaintyRepository
	stressEvidence *ExperimentExecutionStressEvidenceRepository
	validations    *ExperimentValidationRepository
	runs           *BacktestRunRepository
	results        *BacktestResultRepository
	trialLineage   *ExperimentResearchTrialLineageRepository
}

func NewExperimentValidationReportRepository(db backtestRunDB) (*ExperimentValidationReportRepository, error) {
	if db == nil {
		return nil, errors.New("PostgreSQL database is required")
	}
	uncertainties, err := NewExperimentValidationUncertaintyRepository(db)
	if err != nil {
		return nil, err
	}
	stressEvidence, err := NewExperimentExecutionStressEvidenceRepository(db)
	if err != nil {
		return nil, err
	}
	validations, err := NewExperimentValidationRepository(db)
	if err != nil {
		return nil, err
	}
	runs, err := NewBacktestRunRepository(db)
	if err != nil {
		return nil, err
	}
	results, err := NewBacktestResultRepository(db)
	if err != nil {
		return nil, err
	}
	trialLineage, err := NewExperimentResearchTrialLineageRepository(db)
	if err != nil {
		return nil, err
	}
	return &ExperimentValidationReportRepository{
		db: db, uncertainties: uncertainties, stressEvidence: stressEvidence,
		validations: validations, runs: runs, results: results, trialLineage: trialLineage,
	}, nil
}

// Store persists a report only when its protocol exactly matches the
// integrity-verified immutable protocol record. Identical replays are idempotent.
func (r *ExperimentValidationReportRepository) Store(ctx context.Context, experimentID string, artifact experiment.ValidationReportArtifact, createdAt time.Time) (bool, error) {
	if r == nil || r.db == nil || r.uncertainties == nil || r.stressEvidence == nil || strings.TrimSpace(experimentID) != experimentID || experimentID == "" || createdAt.IsZero() || createdAt.Location() != time.UTC {
		return false, fmt.Errorf("%w: canonical experiment ID and UTC timestamp are required", ErrInvalidValidationReport)
	}
	if artifact.ExperimentID != experimentID {
		return false, fmt.Errorf("%w: artifact experiment identity mismatch", ErrInvalidValidationReport)
	}
	if artifact.Uncertainty.Status == "available" {
		verified, err := r.uncertainties.Get(ctx, experimentID, artifact.Protocol.Fingerprint)
		if err != nil {
			return false, fmt.Errorf("%w: resolve persisted uncertainty evidence: %v", ErrInvalidValidationReport, err)
		}
		if artifact.Uncertainty.SourceID != verified.RunID || artifact.Uncertainty.SourceFingerprint != verified.SourceFingerprint ||
			artifact.Uncertainty.Method != verified.Method || artifact.Uncertainty.LowerBound != verified.LowerBound ||
			artifact.Uncertainty.UpperBound != verified.UpperBound {
			return false, fmt.Errorf("%w: report uncertainty differs from verified final-test artifact", ErrInvalidValidationReport)
		}
	}
	if err := r.verifyRobustnessSource(ctx, experimentID, artifact.Protocol.Fingerprint, artifact.Robustness); err != nil {
		return false, err
	}
	if err := artifact.Validate(); err != nil {
		return false, fmt.Errorf("%w: %v", ErrInvalidValidationReport, err)
	}
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("begin validation report persistence: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	var protocolPayload, protocolDigest string
	err = tx.QueryRow(ctx, `SELECT protocol_payload::text,protocol_sha256 FROM cip.experiment_validation_protocols
		WHERE experiment_id=$1 AND protocol_fingerprint=$2 FOR SHARE`, experimentID, artifact.Protocol.Fingerprint).Scan(&protocolPayload, &protocolDigest)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrValidationProtocolNotFound
	}
	if err != nil {
		return false, fmt.Errorf("read parent validation protocol: %w", err)
	}
	if validationDigest(protocolPayload) != protocolDigest {
		return false, fmt.Errorf("%w: parent protocol digest mismatch", ErrInvalidValidationReport)
	}
	var protocol experiment.ValidationProtocol
	if err := json.Unmarshal([]byte(protocolPayload), &protocol); err != nil {
		return false, fmt.Errorf("%w: decode parent protocol: %v", ErrInvalidValidationReport, err)
	}
	if err := protocol.Validate(); err != nil || !reflect.DeepEqual(protocol, artifact.Protocol) {
		return false, fmt.Errorf("%w: report protocol differs from persisted protocol", ErrInvalidValidationReport)
	}
	payload, err := json.Marshal(artifact)
	if err != nil {
		return false, fmt.Errorf("encode validation report: %w", err)
	}
	canonical, err := canonicalValidationJSON(ctx, tx, payload)
	if err != nil {
		return false, err
	}
	digest := validationDigest(canonical)
	tag, err := tx.Exec(ctx, `INSERT INTO cip.experiment_validation_reports
		(experiment_id,protocol_fingerprint,artifact_schema_version,artifact_fingerprint,promotion_eligible,artifact_payload,artifact_sha256,created_at)
		VALUES($1,$2,$3,$4,$5,$6::jsonb,$7,$8) ON CONFLICT DO NOTHING`,
		experimentID, artifact.Protocol.Fingerprint, artifact.SchemaVersion, artifact.Fingerprint, artifact.PromotionEligible, canonical, digest, createdAt)
	if err != nil {
		return false, fmt.Errorf("insert immutable validation report: %w", err)
	}
	if tag.RowsAffected() == 0 {
		var existing, existingDigest, existingFingerprint string
		var schema int
		var eligible bool
		err := tx.QueryRow(ctx, `SELECT artifact_payload::text,artifact_sha256,artifact_fingerprint,artifact_schema_version,promotion_eligible
			FROM cip.experiment_validation_reports WHERE experiment_id=$1 AND protocol_fingerprint=$2 AND artifact_fingerprint=$3 FOR SHARE`, experimentID, artifact.Protocol.Fingerprint, artifact.Fingerprint).
			Scan(&existing, &existingDigest, &existingFingerprint, &schema, &eligible)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, ErrValidationReportConflict
		}
		if err != nil {
			return false, fmt.Errorf("read existing validation report: %w", err)
		}
		if validationDigest(existing) != existingDigest || existingDigest != digest || existing != canonical ||
			existingFingerprint != artifact.Fingerprint || schema != artifact.SchemaVersion || eligible != artifact.PromotionEligible {
			return false, ErrValidationReportConflict
		}
		if err := tx.Commit(ctx); err != nil {
			return false, fmt.Errorf("commit validation report replay: %w", err)
		}
		return false, nil
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("commit validation report: %w", err)
	}
	return true, nil
}

// Get verifies the JSONB digest, normalized columns, embedded protocol and
// every derived promotion decision before returning the report.
func (r *ExperimentValidationReportRepository) Get(ctx context.Context, experimentID, protocolFingerprint string) (experiment.ValidationReportArtifact, error) {
	if r == nil || r.db == nil || r.uncertainties == nil || strings.TrimSpace(experimentID) != experimentID || experimentID == "" || !validValidationRecordKey(experimentID, protocolFingerprint) {
		return experiment.ValidationReportArtifact{}, ErrInvalidValidationReport
	}
	var payload, digest, fingerprint string
	var schema int
	var eligible bool
	err := r.db.QueryRow(ctx, `SELECT artifact_payload::text,artifact_sha256,artifact_fingerprint,artifact_schema_version,promotion_eligible
		FROM cip.experiment_validation_reports WHERE experiment_id=$1 AND protocol_fingerprint=$2
		ORDER BY created_at DESC, artifact_fingerprint DESC LIMIT 1`, experimentID, protocolFingerprint).
		Scan(&payload, &digest, &fingerprint, &schema, &eligible)
	if errors.Is(err, pgx.ErrNoRows) {
		return experiment.ValidationReportArtifact{}, ErrValidationReportNotFound
	}
	if err != nil {
		return experiment.ValidationReportArtifact{}, fmt.Errorf("read validation report: %w", err)
	}
	if validationDigest(payload) != digest {
		return experiment.ValidationReportArtifact{}, fmt.Errorf("%w: JSONB digest mismatch", ErrInvalidValidationReport)
	}
	var artifact experiment.ValidationReportArtifact
	if err := json.Unmarshal([]byte(payload), &artifact); err != nil {
		return experiment.ValidationReportArtifact{}, fmt.Errorf("%w: decode payload: %v", ErrInvalidValidationReport, err)
	}
	if artifact.ExperimentID != experimentID || artifact.Protocol.Fingerprint != protocolFingerprint ||
		artifact.Fingerprint != fingerprint || artifact.SchemaVersion != schema || artifact.PromotionEligible != eligible {
		return experiment.ValidationReportArtifact{}, fmt.Errorf("%w: normalized columns differ from payload", ErrInvalidValidationReport)
	}
	if err := artifact.Validate(); err != nil {
		return experiment.ValidationReportArtifact{}, fmt.Errorf("%w: artifact validation: %v", ErrInvalidValidationReport, err)
	}
	if err := r.verifyRobustnessSource(ctx, experimentID, protocolFingerprint, artifact.Robustness); err != nil {
		return experiment.ValidationReportArtifact{}, err
	}
	if artifact.Uncertainty.Status == "available" {
		verified, err := r.uncertainties.Get(ctx, experimentID, protocolFingerprint)
		if err != nil {
			return experiment.ValidationReportArtifact{}, fmt.Errorf("%w: integrity-read uncertainty source: %v", ErrInvalidValidationReport, err)
		}
		if artifact.Uncertainty.SourceID != verified.RunID || artifact.Uncertainty.SourceFingerprint != verified.SourceFingerprint ||
			artifact.Uncertainty.Method != verified.Method || artifact.Uncertainty.LowerBound != verified.LowerBound ||
			artifact.Uncertainty.UpperBound != verified.UpperBound {
			return experiment.ValidationReportArtifact{}, fmt.Errorf("%w: report uncertainty differs from verified final-test artifact", ErrInvalidValidationReport)
		}
	}
	var protocolPayload, protocolDigest string
	err = r.db.QueryRow(ctx, `SELECT protocol_payload::text,protocol_sha256 FROM cip.experiment_validation_protocols
		WHERE experiment_id=$1 AND protocol_fingerprint=$2`, experimentID, protocolFingerprint).Scan(&protocolPayload, &protocolDigest)
	if errors.Is(err, pgx.ErrNoRows) {
		return experiment.ValidationReportArtifact{}, ErrValidationProtocolNotFound
	}
	if err != nil {
		return experiment.ValidationReportArtifact{}, fmt.Errorf("read report parent protocol: %w", err)
	}
	if validationDigest(protocolPayload) != protocolDigest {
		return experiment.ValidationReportArtifact{}, fmt.Errorf("%w: parent protocol digest mismatch", ErrInvalidValidationReport)
	}
	var protocol experiment.ValidationProtocol
	if err := json.Unmarshal([]byte(protocolPayload), &protocol); err != nil {
		return experiment.ValidationReportArtifact{}, fmt.Errorf("%w: decode parent protocol: %v", ErrInvalidValidationReport, err)
	}
	if err := protocol.Validate(); err != nil || !reflect.DeepEqual(protocol, artifact.Protocol) {
		return experiment.ValidationReportArtifact{}, fmt.Errorf("%w: embedded protocol differs from persisted source", ErrInvalidValidationReport)
	}
	return artifact, nil
}

func (r *ExperimentValidationReportRepository) verifyRobustnessSource(
	ctx context.Context, experimentID, protocolFingerprint string, report *experiment.BiasRobustnessReport,
) error {
	if report == nil {
		return nil
	}
	if r == nil || r.validations == nil || r.runs == nil || r.results == nil || r.stressEvidence == nil || r.trialLineage == nil {
		return fmt.Errorf("%w: robustness source readers are not initialized", ErrInvalidValidationReport)
	}
	protocol, err := r.validations.GetProtocol(ctx, experimentID, protocolFingerprint)
	if err != nil {
		return fmt.Errorf("%w: resolve validation protocol for robustness: %v", ErrInvalidValidationReport, err)
	}
	finalTestRunID, finalTestInputFingerprint, err := r.validations.GetFinalTestRunBinding(ctx, experimentID, protocolFingerprint)
	if err != nil {
		return fmt.Errorf("%w: resolve protocol final-test binding: %v", ErrInvalidValidationReport, err)
	}
	if report.RunID != finalTestRunID || report.InputFingerprint != finalTestInputFingerprint {
		return fmt.Errorf("%w: robustness report is not bound to protocol final-test run", ErrInvalidValidationReport)
	}
	run, err := r.runs.Get(ctx, finalTestRunID)
	if err != nil {
		return fmt.Errorf("%w: integrity-read final-test run: %v", ErrInvalidValidationReport, err)
	}
	simulation, _, resultFingerprint, err := r.results.GetWithFingerprint(ctx, finalTestRunID)
	if err != nil {
		return fmt.Errorf("%w: integrity-read final-test result: %v", ErrInvalidValidationReport, err)
	}
	if run.Status != backtest.BacktestRunSucceeded || run.InputFingerprint != finalTestInputFingerprint ||
		simulation.Validate() != nil || simulation.RunID != finalTestRunID ||
		simulation.DatasetFingerprint != run.Input.Dataset.Fingerprint ||
		report.ResultFingerprint != resultFingerprint || report.DatasetFingerprint != run.Input.Dataset.Fingerprint ||
		report.BaselineNetPnL != validationReportNetPnL(simulation.Trades) {
		return fmt.Errorf("%w: robustness report differs from integrity-verified final-test M13 sources", ErrInvalidValidationReport)
	}

	var scenarios []experiment.ExecutionStressScenario
	if report.StressEvidenceFingerprint != "" {
		stress, err := r.stressEvidence.GetByArtifactFingerprint(ctx, experimentID, report.StressEvidenceFingerprint)
		if err != nil {
			return fmt.Errorf("%w: resolve immutable stress artifact: %v", ErrInvalidValidationReport, err)
		}
		if stress.Plan.BaselineRunID != finalTestRunID ||
			stress.BaselineInputFingerprint != finalTestInputFingerprint ||
			stress.BaselineResultFingerprint != resultFingerprint ||
			stress.BaselineNetPnL != validationReportStressNetPnL(simulation.Trades) {
			return fmt.Errorf("%w: stress artifact baseline differs from final-test sources", ErrInvalidValidationReport)
		}
		if err := r.verifyStressArtifactM13Sources(ctx, stress); err != nil {
			return err
		}
		scenarios = stress.Scenarios
	} else if len(report.StressScenarios) != 0 {
		return fmt.Errorf("%w: robustness report has scenarios without persisted stress evidence", ErrInvalidValidationReport)
	}

	var expected experiment.BiasRobustnessReport
	if report.SchemaVersion == 2 {
		// M15.5.2 reports predate persisted research-trial lineage. Preserve
		// their immutable read path, but accept only the empty legacy evidence
		// payload that the old assembler could produce.
		if !reflect.DeepEqual(report.UniverseEvidence, experiment.UniverseSelectionEvidence{}) ||
			!reflect.DeepEqual(report.MultipleTestingEvidence, experiment.MultipleTestingEvidence{}) {
			return fmt.Errorf("%w: legacy robustness report contains unverifiable universe or trial evidence", ErrInvalidValidationReport)
		}
		expected, err = experiment.BuildBiasRobustnessReport(experiment.BiasRobustnessRequest{
			Manifest: run, ResultFingerprint: resultFingerprint, Simulation: simulation,
			Universe: experiment.UniverseSelectionEvidence{}, MultipleTesting: experiment.MultipleTestingEvidence{},
			StressScenarios: scenarios, StressEvidenceFingerprint: report.StressEvidenceFingerprint,
			Policy: report.Policy,
		})
		if err == nil {
			expected.SchemaVersion = 2
			expected.Fingerprint, err = experiment.FingerprintLegacyBiasRobustnessReportV2(expected)
		}
	} else if report.SchemaVersion == experiment.BiasRobustnessSchemaVersion {
		multipleTesting, lineageErr := r.trialLineage.GetForProtocol(ctx, experimentID, protocol)
		if lineageErr != nil {
			return fmt.Errorf("%w: resolve research trial lineage: %v", ErrInvalidValidationReport, lineageErr)
		}
		expected, err = experiment.BuildBiasRobustnessReport(experiment.BiasRobustnessRequest{
			Manifest: run, ResultFingerprint: resultFingerprint, Simulation: simulation,
			Universe: experiment.UniverseSelectionEvidence{}, MultipleTesting: multipleTesting,
			StressScenarios: scenarios, StressEvidenceFingerprint: report.StressEvidenceFingerprint,
			Policy: report.Policy,
		})
	} else {
		return fmt.Errorf("%w: unsupported robustness report schema version %d", ErrInvalidValidationReport, report.SchemaVersion)
	}
	if err != nil || !reflect.DeepEqual(expected, *report) {
		return fmt.Errorf("%w: robustness report cannot be reconstructed from persisted final-test and research sources", ErrInvalidValidationReport)
	}
	return nil
}

func (r *ExperimentValidationReportRepository) verifyStressArtifactM13Sources(
	ctx context.Context, artifact experiment.ExecutionStressEvidenceArtifact,
) error {
	baseline, err := r.runs.Get(ctx, artifact.Plan.BaselineRunID)
	if err != nil {
		return fmt.Errorf("%w: integrity-read stress baseline run: %v", ErrInvalidValidationReport, err)
	}
	baselineSimulation, _, baselineResultFingerprint, err := r.results.GetWithFingerprint(ctx, baseline.RunID)
	if err != nil {
		return fmt.Errorf("%w: integrity-read stress baseline result: %v", ErrInvalidValidationReport, err)
	}
	nonCostFingerprint, nonCostErr := experiment.FingerprintNonCostBacktestInputs(baseline.Input)
	costFingerprint, costErr := experiment.FingerprintTradingCostPolicy(baseline.Input.TradingCosts)
	if nonCostErr != nil || costErr != nil || baseline.Status != backtest.BacktestRunSucceeded ||
		baseline.InputFingerprint != artifact.BaselineInputFingerprint ||
		baselineResultFingerprint != artifact.BaselineResultFingerprint ||
		nonCostFingerprint != artifact.BaselineNonCostInputFingerprint ||
		costFingerprint != artifact.BaselineCostPolicyFingerprint ||
		baselineSimulation.Validate() != nil || baselineSimulation.RunID != baseline.RunID ||
		baselineSimulation.DatasetFingerprint != baseline.Input.Dataset.Fingerprint ||
		!reflect.DeepEqual(baselineSimulation.TradingCosts, baseline.Input.TradingCosts) ||
		!reflect.DeepEqual(baselineSimulation.CarryCosts, baseline.Input.CarryCosts) ||
		validationReportStressNetPnL(baselineSimulation.Trades) != artifact.BaselineNetPnL {
		return fmt.Errorf("%w: stress baseline no longer matches immutable M13 sources", ErrInvalidValidationReport)
	}
	for _, scenario := range artifact.Scenarios {
		run, err := r.runs.Get(ctx, scenario.RunID)
		if err != nil {
			return fmt.Errorf("%w: integrity-read stress scenario run: %v", ErrInvalidValidationReport, err)
		}
		simulation, _, resultFingerprint, err := r.results.GetWithFingerprint(ctx, scenario.RunID)
		if err != nil {
			return fmt.Errorf("%w: integrity-read stress scenario result: %v", ErrInvalidValidationReport, err)
		}
		scenarioNonCostFingerprint, scenarioNonCostErr := experiment.FingerprintNonCostBacktestInputs(run.Input)
		scenarioCostFingerprint, scenarioCostErr := experiment.FingerprintTradingCostPolicy(run.Input.TradingCosts)
		if scenarioNonCostErr != nil || scenarioCostErr != nil || run.Status != backtest.BacktestRunSucceeded ||
			run.InputFingerprint != scenario.InputFingerprint || resultFingerprint != scenario.ResultFingerprint ||
			scenarioNonCostFingerprint != scenario.NonCostInputFingerprint ||
			scenarioCostFingerprint != scenario.CostPolicyFingerprint ||
			scenario.NonCostInputFingerprint != artifact.BaselineNonCostInputFingerprint ||
			!scenario.Adverse || scenario.AmbiguousOHLCRule != "stop_first" ||
			simulation.Validate() != nil || simulation.RunID != run.RunID ||
			simulation.DatasetFingerprint != run.Input.Dataset.Fingerprint ||
			!reflect.DeepEqual(simulation.TradingCosts, run.Input.TradingCosts) ||
			!reflect.DeepEqual(simulation.CarryCosts, run.Input.CarryCosts) ||
			validationReportStressNetPnL(simulation.Trades) != scenario.NetPnL {
			return fmt.Errorf("%w: stress scenario %s no longer matches immutable M13 sources", ErrInvalidValidationReport, scenario.ID)
		}
	}
	return nil
}

func validationReportNetPnL(trades []backtest.TradeRecord) string {
	total := new(big.Rat)
	for _, trade := range trades {
		value, ok := new(big.Rat).SetString(trade.NetPnL)
		if !ok {
			return ""
		}
		total.Add(total, value)
	}
	return total.FloatString(18)
}

func validationReportStressNetPnL(trades []backtest.TradeRecord) string {
	value := validationReportNetPnL(trades)
	value = strings.TrimRight(strings.TrimRight(value, "0"), ".")
	if value == "" || value == "-0" {
		return "0"
	}
	return value
}

func validationReportStrictlyMoreAdverse(candidate, baseline backtest.TradingCostPolicy) bool {
	if candidate.Validate() != nil || baseline.Validate() != nil {
		return false
	}
	candidateFee, okCandidate := new(big.Rat).SetString(candidate.FeeRate)
	baselineFee, okBaseline := new(big.Rat).SetString(baseline.FeeRate)
	if !okCandidate || !okBaseline || candidateFee.Cmp(baselineFee) < 0 ||
		candidate.SpreadBPS < baseline.SpreadBPS || candidate.SlippageBPS < baseline.SlippageBPS {
		return false
	}
	return candidateFee.Cmp(baselineFee) > 0 ||
		candidate.SpreadBPS > baseline.SpreadBPS ||
		candidate.SlippageBPS > baseline.SlippageBPS
}
