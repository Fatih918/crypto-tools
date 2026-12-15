package database

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
	"github.com/Fatih918/crypto-tools/internal/experiment"
)

func TestExperimentPartitionSampleEvidenceRejectsMismatchedM13Digest(t *testing.T) {
	databaseURL := os.Getenv("CIP_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("CIP_TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := Open(ctx, PoolConfig{URL: databaseURL, MaxConns: 5, MinConns: 0, HealthTimeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("open integration database: %v", err)
	}
	defer pool.Close()
	if err := ApplyMigrations(ctx, pool); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}

	plan, split, _, _ := selectionRepositoryFixture(t)
	experimentID := integrationExperimentUUID(t)
	now := time.Date(2026, 12, 14, 5, 0, 0, 0, time.UTC)
	plans, err := NewExperimentRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := plans.Create(ctx, experimentID, plan, now); err != nil {
		t.Fatalf("persist experiment plan: %v", err)
	}

	execution, _, err := experiment.BuildPartitionExecution(plan, plan.Trials[0].ID, split, experiment.PartitionTrain)
	if err != nil {
		t.Fatalf("build train partition execution: %v", err)
	}
	executions, err := NewExperimentPartitionExecutionRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if created, err := executions.Store(ctx, experimentID, execution, split, now.Add(time.Minute)); err != nil || !created {
		t.Fatalf("persist partition execution = (%v, %v), want (true, nil)", created, err)
	}

	// The fixture has a succeeded M13 manifest and result envelope, but the
	// partition event deliberately carries a different result digest.
	m13 := createSelectionRepositoryEvidence(
		t, ctx, pool, plan, split, plan.Trials[0], experiment.PartitionTrain,
		selectionRepositoryExecutionFingerprint(t, plan.BaseInput), "e",
	)
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin partition event transaction: %v", err)
	}
	if err := executions.AppendEventInTx(ctx, tx, experimentID, execution.ID, experiment.PartitionExecutionEvent{
		AttemptNumber: 1, Type: "running", OccurredAt: now.Add(time.Minute + time.Second),
		BacktestRunID: m13.RunID,
	}); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("append running partition event: %v", err)
	}
	if err := executions.AppendEventInTx(ctx, tx, experimentID, execution.ID, experiment.PartitionExecutionEvent{
		AttemptNumber: 1, Type: "succeeded", OccurredAt: now.Add(time.Minute + 2*time.Second),
		BacktestRunID: m13.RunID, ResultFingerprint: strings.Repeat("f", 64),
	}); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("append succeeded partition event: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit partition events: %v", err)
	}

	repository, err := NewExperimentPartitionSampleEvidenceRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if _, created, err := repository.Store(ctx, experimentID, execution.ID, now.Add(3*time.Minute)); err == nil || created {
		t.Fatalf("mismatched M13 result digest store = (created=%v, err=%v), want rejection", created, err)
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM cip.experiment_partition_sample_evidence
		WHERE experiment_id=$1 AND partition_execution_id=$2`, experimentID, execution.ID).Scan(&count); err != nil {
		t.Fatalf("count persisted evidence: %v", err)
	}
	if count != 0 {
		t.Fatalf("mismatched evidence persisted %d rows, want 0", count)
	}
	if _, err := repository.Get(ctx, experimentID, execution.ID); !errors.Is(err, ErrPartitionSampleEvidenceNotFound) {
		t.Fatalf("missing evidence lookup error = %v, want ErrPartitionSampleEvidenceNotFound", err)
	}
}

func TestExperimentPartitionSampleEvidencePostgresPositivePaths(t *testing.T) {
	databaseURL := os.Getenv("CIP_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("CIP_TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool, err := Open(ctx, PoolConfig{URL: databaseURL, MaxConns: 5, MinConns: 0, HealthTimeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("open integration database: %v", err)
	}
	defer pool.Close()
	if err := ApplyMigrations(ctx, pool); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}

	for _, withTrade := range []bool{true, false} {
		name := "zero-trade"
		if withTrade {
			name = "non-empty-trade"
		}
		t.Run(name, func(t *testing.T) {
			plan, split, _, _ := selectionRepositoryFixture(t)
			experimentID := integrationExperimentUUID(t)
			now := time.Date(2026, 12, 15, 5, 0, 0, 0, time.UTC)
			plans, err := NewExperimentRepository(pool)
			if err != nil {
				t.Fatal(err)
			}
			if err := plans.Create(ctx, experimentID, plan, now); err != nil {
				t.Fatalf("persist experiment plan: %v", err)
			}
			execution, input, err := experiment.BuildPartitionExecution(plan, plan.Trials[0].ID, split, experiment.PartitionTrain)
			if err != nil {
				t.Fatalf("build train partition execution: %v", err)
			}
			executions, err := NewExperimentPartitionExecutionRepository(pool)
			if err != nil {
				t.Fatal(err)
			}
			if created, err := executions.Store(ctx, experimentID, execution, split, now); err != nil || !created {
				t.Fatalf("persist partition execution = (%v, %v), want (true, nil)", created, err)
			}

			runID := "partition-evidence-" + experimentID + "-" + name
			entryAt := input.Range.Start.Add(2 * time.Hour)
			signals := []backtest.PortfolioSignal{}
			if withTrade {
				signals = append(signals, backtest.PortfolioSignal{
					CandidateID: "candidate-" + name, InstrumentID: input.Scopes[0].InstrumentID,
					Timeframe: input.Scopes[0].Timeframe, Side: backtest.OutcomeSideLong,
					ConfirmedAt: entryAt, StructuralStop: "95",
					FeatureRangeStart: entryAt.Add(-2 * time.Hour),
					FeatureRangeEnd:   entryAt.Add(-time.Hour),
					AvailableAt:       entryAt.Add(-time.Hour),
				})
			}
			candles := []backtest.PortfolioCandle{
				{InstrumentID: input.Scopes[0].InstrumentID, Timeframe: input.Scopes[0].Timeframe,
					OpenTime: entryAt, Open: "100", High: "102", Low: "99", Close: "101",
					IsFinal: true, QualityStatus: "valid"},
				{InstrumentID: input.Scopes[0].InstrumentID, Timeframe: input.Scopes[0].Timeframe,
					OpenTime: entryAt.Add(time.Hour), Open: "101", High: "112", Low: "100", Close: "111",
					IsFinal: true, QualityStatus: "valid"},
			}
			simulation, err := backtest.SimulatePortfolio(backtest.PortfolioSimulationRequest{
				RunID: runID, DatasetFingerprint: plan.DatasetFingerprint, Range: input.Range,
				Scopes: input.Scopes, Config: input.Portfolio, Execution: input.Execution,
				TradingCosts: input.TradingCosts, CarryCosts: input.CarryCosts,
				Signals: signals, Candles: candles,
			})
			if err != nil {
				t.Fatalf("simulate partition fixture: %v", err)
			}
			expectedSamples := 0
			if withTrade {
				expectedSamples = 1
			}
			if len(simulation.Trades) != expectedSamples {
				t.Fatalf("fixture produced %d trades, want %d", len(simulation.Trades), expectedSamples)
			}
			metrics, err := backtest.CalculatePerformanceMetrics(backtest.PerformanceMetricsRequest{
				Policy: input.Performance, InitialEquity: input.Portfolio.InitialCash,
				EvaluationStart: input.Range.Start, EvaluationEnd: input.Range.End,
				Simulation: simulation,
			})
			if err != nil {
				t.Fatalf("calculate partition metrics: %v", err)
			}

			inputFingerprint, err := backtest.FingerprintBacktestInput(input)
			if err != nil {
				t.Fatalf("fingerprint partition input: %v", err)
			}
			startedAt, finishedAt := now.Add(time.Second), now.Add(2*time.Second)
			manifest := backtest.BacktestRunManifest{
				SchemaVersion: backtest.BacktestRunManifestSchemaVersion,
				RunID:         runID, Input: input, InputFingerprint: inputFingerprint,
				Status: backtest.BacktestRunQueued, CreatedAt: now,
				Warnings: []string{}, MissingData: []backtest.BacktestMissingData{},
			}
			runs, err := NewBacktestRunRepository(pool)
			if err != nil {
				t.Fatal(err)
			}
			if err := runs.Create(ctx, manifest); err != nil {
				t.Fatalf("create M13 run: %v", err)
			}
			if err := runs.AppendStatus(ctx, runID, backtest.BacktestRunRunning, startedAt); err != nil {
				t.Fatalf("start M13 run: %v", err)
			}
			if err := runs.AppendStatus(ctx, runID, backtest.BacktestRunSucceeded, finishedAt); err != nil {
				t.Fatalf("succeed M13 run: %v", err)
			}
			results, err := NewBacktestResultRepository(pool)
			if err != nil {
				t.Fatal(err)
			}
			if err := results.Store(ctx, simulation, metrics); err != nil {
				t.Fatalf("persist M13 result: %v", err)
			}
			var resultFingerprint string
			if err := pool.QueryRow(ctx, "SELECT result_fingerprint FROM cip.backtest_run_results WHERE run_id=$1", runID).Scan(&resultFingerprint); err != nil {
				t.Fatalf("read M13 result fingerprint: %v", err)
			}

			tx, err := pool.Begin(ctx)
			if err != nil {
				t.Fatalf("begin partition lifecycle transaction: %v", err)
			}
			if err := executions.AppendEventInTx(ctx, tx, experimentID, execution.ID, experiment.PartitionExecutionEvent{
				AttemptNumber: 1, Type: "running", OccurredAt: startedAt, BacktestRunID: runID,
			}); err != nil {
				_ = tx.Rollback(ctx)
				t.Fatalf("append partition running event: %v", err)
			}
			if err := executions.AppendEventInTx(ctx, tx, experimentID, execution.ID, experiment.PartitionExecutionEvent{
				AttemptNumber: 1, Type: "succeeded", OccurredAt: finishedAt,
				BacktestRunID: runID, ResultFingerprint: resultFingerprint,
			}); err != nil {
				_ = tx.Rollback(ctx)
				t.Fatalf("append partition succeeded event: %v", err)
			}
			if err := tx.Commit(ctx); err != nil {
				t.Fatalf("commit partition lifecycle: %v", err)
			}

			repository, err := NewExperimentPartitionSampleEvidenceRepository(pool)
			if err != nil {
				t.Fatal(err)
			}
			artifact, created, err := repository.Store(ctx, experimentID, execution.ID, finishedAt.Add(time.Second))
			if err != nil || !created {
				t.Fatalf("first evidence store = (created=%v, err=%v), want (true, nil)", created, err)
			}
			if len(artifact.Windows) != expectedSamples {
				t.Fatalf("stored evidence has %d windows, want %d", len(artifact.Windows), expectedSamples)
			}
			again, created, err := repository.Store(ctx, experimentID, execution.ID, finishedAt.Add(2*time.Second))
			if err != nil || created || again.Fingerprint != artifact.Fingerprint {
				t.Fatalf("idempotent evidence store = (created=%v, err=%v), fingerprint=%q", created, err, again.Fingerprint)
			}
			loaded, err := repository.Get(ctx, experimentID, execution.ID)
			if err != nil {
				t.Fatalf("retrieve persisted evidence: %v", err)
			}
			if loaded.Fingerprint != artifact.Fingerprint || loaded.ResultFingerprint != resultFingerprint ||
				len(loaded.Windows) != expectedSamples || loaded.RunID != runID {
				t.Fatalf("retrieved evidence differs from source: %+v", loaded)
			}
			var sampleCount int
			if err := pool.QueryRow(ctx, `SELECT sample_count FROM cip.experiment_partition_sample_evidence
				WHERE experiment_id=$1 AND partition_execution_id=$2`, experimentID, execution.ID).Scan(&sampleCount); err != nil {
				t.Fatalf("read persisted sample count: %v", err)
			}
			if sampleCount != expectedSamples {
				t.Fatalf("persisted sample_count = %d, want %d", sampleCount, expectedSamples)
			}
			if _, err := pool.Exec(ctx, `UPDATE cip.experiment_partition_sample_evidence
				SET sample_count=sample_count WHERE experiment_id=$1 AND partition_execution_id=$2`,
				experimentID, execution.ID); err == nil {
				t.Fatal("append-only evidence table accepted an update")
			}
			if _, err := repository.Get(ctx, experimentID, execution.ID); err != nil {
				t.Fatalf("evidence retrieval failed after rejected tamper attempt: %v", err)
			}
		})
	}
}
