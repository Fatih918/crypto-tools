package database

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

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
		Name: "Selection Artifact Test", Hypothesis: "Test-only immutable artifact persistence.",
		MarketTypes: []string{"spot"}, Directions: []string{"long"}, Timeframes: []string{"1h"},
		Parameters: []strategy.ParameterDefinition{
			{Name: "window", Type: strategy.ParameterInteger, Required: true, Minimum: &minimum, Maximum: &maximum},
			{Name: "enabled", Type: strategy.ParameterBoolean, Default: json.RawMessage("true")},
		},
		RequiredData: []strategy.DataRequirement{{ID: "ohlcv", Description: "Finalized OHLCV", Finality: "finalized", Quality: "trusted"}},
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
			ID: "selection-artifact-dataset", ProviderID: "binance",
			Fingerprint: backtest.FingerprintDataset([]byte("selection-artifact-fixed-candles")),
		},
		Scopes: []backtest.InstrumentScope{{InstrumentID: "BTCUSDT", VenueID: "binance", MarketType: "spot", Timeframe: "1h"}},
		Range: backtest.EvaluationRange{
			Start: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
			End: time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC),
		},
		UniversePolicy: "fixed-universe-v1",
		Execution: backtest.DefaultExecutionPolicy(),
		Portfolio: backtest.PortfolioConfig{
			QuoteCurrency: "USDT", InitialCash: "10000", MaxOpenPositions: 1,
			Sizing: backtest.PositionSizingPolicy{
				Method: "fixed_risk", RiskBudgetBPS: 100, MaxNotionalBPS: 10000,
				QuantityStep: "0.000001", MinimumQuantity: "0.000001",
			},
		},
		TradingCosts: backtest.DefaultTradingCostPolicy(),
		CarryCosts: backtest.DefaultCarryCostPolicy(),
		EngineVersion: backtest.BacktestEngineVersionV1,
		Performance: backtest.DefaultPerformancePolicy(),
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
		Direction: experiment.SelectionMaximize, MinTrainSamples: 1, MinValidationSamples: 1,
	}
	candidates := make([]experiment.TrialSelectionEvidence, 0, plan.TrialCount)
	for _, trial := range plan.Trials {
		candidates = append(candidates, experiment.TrialSelectionEvidence{
			TrialID: trial.ID, Ordinal: trial.Ordinal,
			ParameterFingerprint: trial.ParameterFingerprint,
			Status: experiment.TrialFailed, FailureReason: "fixture failure",
		})
	}
	return plan, split, policy, candidates
}
