package database

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Fatih918/crypto-tools/internal/backtest"
	"github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/strategy"
)

func TestExperimentSelectionRepositoryPostgresIntegration(t *testing.T) {
	databaseURL := os.Getenv("CIP_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("CIP_TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := Open(ctx, PoolConfig{URL: databaseURL, MaxConns: 4, MinConns: 0, HealthTimeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("open integration database: %v", err)
	}
	defer pool.Close()
	if err := ApplyMigrations(ctx, pool); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}

	plan, split, policy, candidates := selectionRepositoryFixture(t)
	experimentID := integrationExperimentUUID(t)
	now := time.Date(2026, 12, 14, 4, 0, 0, 0, time.UTC)
	plans, err := NewExperimentRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := plans.Create(ctx, experimentID, plan, now); err != nil {
		t.Fatalf("persist experiment plan: %v", err)
	}
	artifact, err := experiment.BuildSelectionArtifact(plan, split, policy, candidates)
	if err != nil {
		t.Fatalf("build immutable selection artifact: %v", err)
	}
	repository, err := NewExperimentSelectionRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	created, err := repository.Store(ctx, experimentID, artifact, now.Add(time.Minute))
	if err != nil || !created {
		t.Fatalf("first artifact store = (%v, %v), want (true, nil)", created, err)
	}
	created, err = repository.Store(ctx, experimentID, artifact, now.Add(2*time.Minute))
	if err != nil || created {
		t.Fatalf("idempotent artifact store = (%v, %v), want (false, nil)", created, err)
	}
	loaded, err := repository.Get(ctx, experimentID, artifact.Fingerprint)
	if err != nil {
		t.Fatalf("read persisted selection artifact: %v", err)
	}
	if loaded.Fingerprint != artifact.Fingerprint ||
		loaded.Selection.Fingerprint != artifact.Selection.Fingerprint ||
		len(loaded.Candidates) != plan.TrialCount ||
		loaded.Selection.SelectedTrialID != "" {
		t.Fatalf("loaded artifact differs from persisted no-selection artifact: %+v", loaded)
	}
	if _, err := repository.Get(ctx, experimentID, strings.Repeat("a", 64)); !errors.Is(err, ErrSelectionArtifactNotFound) {
		t.Fatalf("missing artifact error = %v, want ErrSelectionArtifactNotFound", err)
	}

	encodedArtifact, err := json.Marshal(artifact)
	if err != nil {
		t.Fatal(err)
	}
	var tampered experiment.SelectionArtifact
	if err := json.Unmarshal(encodedArtifact, &tampered); err != nil {
		t.Fatal(err)
	}
	tampered.Candidates[0].FailureReason = "altered after selection"
	if _, err := repository.Store(ctx, experimentID, tampered, now.Add(3*time.Minute)); err == nil {
		t.Fatal("tampered artifact was persisted")
	}
	if _, err := repository.Store(ctx, integrationExperimentUUID(t), artifact, now.Add(4*time.Minute)); !errors.Is(err, ErrExperimentNotFound) {
		t.Fatalf("unknown experiment error = %v, want ErrExperimentNotFound", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE cip.experiment_selection_artifacts
		SET created_at=$1 WHERE experiment_id=$2 AND artifact_fingerprint=$3`,
		now.Add(5*time.Minute), experimentID, artifact.Fingerprint); err == nil {
		t.Fatal("immutable selection artifact update was accepted")
	}
	if _, err := pool.Exec(ctx, `DELETE FROM cip.experiment_selection_artifacts
		WHERE experiment_id=$1 AND artifact_fingerprint=$2`, experimentID, artifact.Fingerprint); err == nil {
		t.Fatal("immutable selection artifact delete was accepted")
	}
}

func selectionRepositoryFixture(t *testing.T) (experiment.Plan, experiment.LeakageSafeSplit, experiment.SelectionPolicy, []experiment.TrialSelectionEvidence) {
	t.Helper()
	minimum, maximum := 1.0, 10.0
	definition := strategy.Definition{
		Identity: backtest.StrategyIdentity{ID: "cip.test.selection-artifact", Version: 1},
		Name:     "Selection Artifact Test", Hypothesis: "Test-only immutable artifact persistence.",
		MarketTypes: []string{"spot"}, Directions: []string{"long"}, Timeframes: []string{"1h"},
		Parameters: []strategy.ParameterDefinition{
			{Name: "window", Type: strategy.ParameterInteger, Required: true, Minimum: &minimum, Maximum: &maximum},
			{Name: "threshold", Type: strategy.ParameterNumber, Default: json.RawMessage("5"), Minimum: &minimum, Maximum: &maximum},
			{Name: "enabled", Type: strategy.ParameterBoolean, Default: json.RawMessage("true")},
		},
		RequiredData:       []strategy.DataRequirement{{ID: "ohlcv", Description: "Finalized OHLCV", Finality: "finalized", Quality: "trusted"}},
		SignalAvailability: "After confirmation.", EntrySemantics: "Next open.",
		StopSemantics: "Structural.", InvalidationSemantics: "Structure invalidation.",
		ExitSemantics: "Fixed risk multiple.", UnsupportedBehavior: "Reject unsupported inputs.",
		ImplementationID: "cip.test.selection-artifact.v1",
	}
	input := backtest.BacktestReproducibilityInput{
		Strategy: backtest.StrategyConfiguration{
			Identity: definition.Identity, ImplementationID: definition.ImplementationID,
			Parameters: json.RawMessage(`{}`),
		},
		Dataset: backtest.DatasetIdentity{
			ID: "selection-artifact-dataset-" + integrationExperimentUUID(t), ProviderID: "binance",
			Fingerprint: backtest.FingerprintDataset([]byte(integrationExperimentUUID(t))),
		},
		Scopes: []backtest.InstrumentScope{{InstrumentID: "BTCUSDT", VenueID: "binance", MarketType: "spot", Timeframe: "1h"}},
		Range: backtest.EvaluationRange{
			Start: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
			End:   time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC),
		},
		UniversePolicy: "fixed-universe-v1",
		Execution:      backtest.DefaultExecutionPolicy(),
		Portfolio: backtest.PortfolioConfig{
			QuoteCurrency: "USDT", InitialCash: "10000", MaxOpenPositions: 1,
			Sizing: backtest.PositionSizingPolicy{
				Method: "fixed_risk", RiskBudgetBPS: 100, MaxNotionalBPS: 10000,
				QuantityStep: "0.000001", MinimumQuantity: "0.000001",
			},
		},
		TradingCosts:  backtest.DefaultTradingCostPolicy(),
		CarryCosts:    backtest.DefaultCarryCostPolicy(),
		EngineVersion: backtest.BacktestEngineVersionV1,
		Performance:   backtest.DefaultPerformancePolicy(),
	}
	plan, err := experiment.BuildPlan(definition, input, []experiment.ParameterGridDimension{
		{Name: "window", Values: []json.RawMessage{json.RawMessage("3"), json.RawMessage("5")}},
	}, 100, experiment.DefaultResourceLimits())
	if err != nil {
		t.Fatalf("build experiment plan: %v", err)
	}
	source, err := experiment.BuildChronologicalSplit(plan.DatasetFingerprint, plan.BaseInput.Range, plan.BaseInput.Scopes, experiment.DefaultSplitRatios())
	if err != nil {
		t.Fatalf("build chronological split: %v", err)
	}
	split, err := experiment.ApplyPurgeEmbargo(source, experiment.PurgeEmbargoPolicy{PurgeDuration: time.Hour, EmbargoDuration: time.Hour})
	if err != nil {
		t.Fatalf("apply purge/embargo: %v", err)
	}
	policy := experiment.SelectionPolicy{
		ID: "persisted-selection", Version: 1,
		PrimaryMetric: experiment.SelectionMetricTotalReturnPercent,
		Direction:     experiment.SelectionMaximize, MinTrainSamples: 1, MinValidationSamples: 1,
	}
	candidates := make([]experiment.TrialSelectionEvidence, 0, plan.TrialCount)
	for _, trial := range plan.Trials {
		candidates = append(candidates, experiment.TrialSelectionEvidence{
			TrialID: trial.ID, Ordinal: trial.Ordinal,
			ParameterFingerprint: trial.ParameterFingerprint,
			Status:               experiment.TrialFailed, FailureReason: "fixture failure",
		})
	}
	return plan, split, policy, candidates
}

func TestExperimentSelectionRepositoryVerifiesM13EvidenceReferences(t *testing.T) {
	databaseURL := os.Getenv("CIP_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("CIP_TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := Open(ctx, PoolConfig{URL: databaseURL, MaxConns: 4, MinConns: 0, HealthTimeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("open integration database: %v", err)
	}
	defer pool.Close()
	if err := ApplyMigrations(ctx, pool); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}

	plan, split, policy, candidates := selectionRepositoryFixture(t)
	experimentID := integrationExperimentUUID(t)
	now := time.Date(2026, 12, 14, 5, 0, 0, 0, time.UTC)
	plans, err := NewExperimentRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := plans.Create(ctx, experimentID, plan, now); err != nil {
		t.Fatalf("persist experiment plan: %v", err)
	}
	executionFingerprint := selectionRepositoryExecutionFingerprint(t, plan.BaseInput)
	trial := plan.Trials[0]
	train := createSelectionRepositoryEvidence(t, ctx, pool, plan, split, trial, experiment.PartitionTrain, executionFingerprint, "e")
	validation := createSelectionRepositoryEvidence(t, ctx, pool, plan, split, trial, experiment.PartitionValidation, executionFingerprint, "f")
	candidates[0] = experiment.TrialSelectionEvidence{
		TrialID: trial.ID, Ordinal: trial.Ordinal, ParameterFingerprint: trial.ParameterFingerprint,
		Status: experiment.TrialSucceeded, Train: &train, Validation: &validation,
	}
	artifact, err := experiment.BuildSelectionArtifact(plan, split, policy, candidates)
	if err != nil {
		t.Fatalf("build selection artifact: %v", err)
	}
	repository, err := NewExperimentSelectionRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	created, err := repository.Store(ctx, experimentID, artifact, now.Add(time.Minute))
	if err != nil || !created {
		t.Fatalf("store selection with successful M13 evidence = (%v, %v)", created, err)
	}
	loaded, err := repository.Get(ctx, experimentID, artifact.Fingerprint)
	if err != nil {
		t.Fatalf("read selection with successful M13 evidence: %v", err)
	}
	if loaded.Candidates[0].Train.RunID != train.RunID ||
		loaded.Candidates[0].Validation.RunID != validation.RunID {
		t.Fatal("persisted evidence references changed")
	}
}

func selectionRepositoryExecutionFingerprint(t *testing.T, input backtest.BacktestReproducibilityInput) string {
	t.Helper()
	payload := struct {
		UniversePolicy string                     `json:"universe_policy"`
		Execution      backtest.ExecutionPolicy   `json:"execution"`
		Portfolio      backtest.PortfolioConfig   `json:"portfolio"`
		TradingCosts   backtest.TradingCostPolicy `json:"trading_costs"`
		CarryCosts     backtest.CarryCostPolicy   `json:"carry_costs"`
		EngineVersion  string                     `json:"engine_version"`
		Performance    backtest.PerformancePolicy `json:"performance"`
	}{input.UniversePolicy, input.Execution, input.Portfolio, input.TradingCosts, input.CarryCosts, input.EngineVersion, input.Performance}
	encoded, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])
}

func createSelectionRepositoryEvidence(
	t *testing.T,
	ctx context.Context,
	pool *pgxpool.Pool,
	plan experiment.Plan,
	split experiment.LeakageSafeSplit,
	trial experiment.Trial,
	partitionName experiment.PartitionName,
	executionFingerprint string,
	resultDigestChar string,
) experiment.PartitionSelectionEvidence {
	t.Helper()
	var partition experiment.LeakageSafePartition
	for _, item := range split.Partitions {
		if item.Name == partitionName {
			partition = item
			break
		}
	}
	input, err := plan.InputForTrial(trial.Ordinal)
	if err != nil {
		t.Fatal(err)
	}
	input.Range = partition.UsableRange
	inputFingerprint, err := backtest.FingerprintBacktestInput(input)
	if err != nil {
		t.Fatal(err)
	}
	runID := fmt.Sprintf("selection-%s-%s-%s", integrationExperimentUUID(t), trial.ID, partitionName)
	resultFingerprint := strings.Repeat(resultDigestChar, 64)
	now := time.Date(2026, 12, 14, 5, 1, 0, 0, time.UTC)
	startedAt, finishedAt := now.Add(time.Second), now.Add(2*time.Second)
	manifest := backtest.BacktestRunManifest{
		SchemaVersion: backtest.BacktestRunManifestSchemaVersion,
		RunID:         runID, Input: input, InputFingerprint: inputFingerprint,
		Status: backtest.BacktestRunSucceeded, CreatedAt: now,
		StartedAt: &startedAt, FinishedAt: &finishedAt,
		Warnings: []string{}, MissingData: []backtest.BacktestMissingData{},
	}
	manifestPayload, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	tradingCosts, err := json.Marshal(input.TradingCosts)
	if err != nil {
		t.Fatal(err)
	}
	carryCosts, err := json.Marshal(input.CarryCosts)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(ctx, `INSERT INTO cip.backtest_runs
		(run_id, manifest_schema_version, input_fingerprint, manifest, created_at)
		VALUES ($1,$2,$3,$4::jsonb,$5)`,
		runID, manifest.SchemaVersion, inputFingerprint, string(manifestPayload), now); err != nil {
		t.Fatalf("insert M13 run manifest: %v", err)
	}
	for _, status := range []backtest.BacktestRunStatus{
		backtest.BacktestRunQueued, backtest.BacktestRunRunning, backtest.BacktestRunSucceeded,
	} {
		occurredAt := now
		if status == backtest.BacktestRunRunning {
			occurredAt = startedAt
		}
		if status == backtest.BacktestRunSucceeded {
			occurredAt = finishedAt
		}
		if _, err := tx.Exec(ctx, `INSERT INTO cip.backtest_run_events (run_id,status,occurred_at) VALUES ($1,$2,$3)`, runID, status, occurredAt); err != nil {
			t.Fatalf("insert M13 run event %s: %v", status, err)
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO cip.backtest_run_results
		(run_id,result_schema_version,result_fingerprint,trading_cost_policy,carry_cost_policy)
		VALUES ($1,1,$2,$3::jsonb,$4::jsonb)`,
		runID, resultFingerprint, string(tradingCosts), string(carryCosts)); err != nil {
		t.Fatalf("insert M13 result identity: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit M13 evidence fixture: %v", err)
	}

	sampleStart := partition.UsableRange.Start.Add(2 * time.Hour)
	samples := []experiment.SampleWindow{{
		SampleID:     trial.ID + "-" + string(partitionName) + "-sample",
		Partition:    partitionName,
		FeatureRange: experiment.UTCInterval{Start: sampleStart, End: sampleStart.Add(time.Hour)},
		AvailableAt:  sampleStart.Add(time.Hour),
		OutcomeRange: experiment.UTCInterval{Start: sampleStart.Add(time.Hour), End: sampleStart.Add(2 * time.Hour)},
	}}
	validation, err := experiment.ValidateSampleWindows(split, samples)
	if err != nil {
		t.Fatalf("validate trade-backed sample fixture: %v", err)
	}
	return experiment.PartitionSelectionEvidence{
		Partition: partitionName, RunID: runID, ResultFingerprint: resultFingerprint,
		InputFingerprint: inputFingerprint, Range: partition.UsableRange,
		DatasetFingerprint: plan.DatasetFingerprint, Strategy: plan.Strategy,
		ImplementationID: plan.ImplementationID, ParameterFingerprint: trial.ParameterFingerprint,
		ExecutionAssumptionsFingerprint: executionFingerprint,
		EngineVersion:                   plan.BaseInput.EngineVersion, PerformancePolicy: plan.BaseInput.Performance,
		SampleValidation: validation,
		Metrics: backtest.PerformanceMetrics{
			Policy: plan.BaseInput.Performance, TradeMetricsStatus: backtest.MetricAvailable,
			TradeCount: 1, NetExpectancyPerTrade: "1", AverageRealizedR: "1",
			ProfitFactorStatus: backtest.MetricAvailable, ProfitFactor: "1",
			TotalReturnPercent: "1", MaxDrawdownPercent: "0", ExposurePercent: "1",
		},
	}
}
