package experiment

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
	domain "github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
	"github.com/Fatih918/crypto-tools/internal/strategy"
	"github.com/jackc/pgx/v5"
)

type validationDispatchQueueStub struct {
	delegate interface {
		EnqueueInTx(context.Context, pgx.Tx, jobs.EnqueueRequest) (jobs.Job, error)
	}
	err error
}

func (q validationDispatchQueueStub) EnqueueInTx(ctx context.Context, tx pgx.Tx, request jobs.EnqueueRequest) (jobs.Job, error) {
	if q.err != nil {
		return jobs.Job{}, q.err
	}
	return q.delegate.EnqueueInTx(ctx, tx, request)
}

func TestValidationEvaluationDispatchPostgresAcceptance(t *testing.T) {
	pool := openExperimentSubmissionDatabase(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	plan := validationDispatchPlan(t)
	experimentID := submissionUUID(t)
	createdAt := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	plans, err := database.NewExperimentRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := plans.Create(ctx, experimentID, plan, createdAt); err != nil {
		t.Fatalf("persist parent experiment: %v", err)
	}
	validationRepository, err := database.NewExperimentValidationRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	protocol := validationDispatchProtocol(t, plan.BaseInput)
	if _, err := validationRepository.StoreProtocol(ctx, experimentID, protocol, createdAt.Add(time.Minute)); err != nil {
		t.Fatalf("persist validation protocol: %v", err)
	}
	manifest, err := domain.BuildValidationEvaluationManifest(protocol, domain.ValidationRoleWalkForwardTest, "wf-01")
	if err != nil {
		t.Fatalf("build evaluation manifest: %v", err)
	}
	if _, err := validationRepository.StoreManifest(ctx, experimentID, protocol.Fingerprint, manifest, createdAt.Add(2*time.Minute)); err != nil {
		t.Fatalf("persist evaluation manifest: %v", err)
	}
	queue, err := jobs.NewRepository(pool)
	if err != nil {
		t.Fatal(err)
	}

	// A failed queue admission must leave no job but must append a durable
	// failed attempt in the same transaction.
	failedService, err := NewValidationEvaluationDispatchServiceWithRepositories(
		pool, validationRepository, validationRepository, validationRepository,
		validationDispatchQueueStub{err: jobs.ErrQueueFull}, queue,
	)
	if err != nil {
		t.Fatal(err)
	}
	request := ValidationEvaluationDispatchRequest{
		ExperimentID: experimentID, EvaluationID: manifest.EvaluationID,
		CreatedAt: createdAt.Add(3 * time.Minute),
	}
	failed, err := failedService.Submit(ctx, request)
	if !errors.Is(err, jobs.ErrQueueFull) {
		t.Fatalf("queue-full submission error=%v, want ErrQueueFull", err)
	}
	if failed.Attempt.Outcome != domain.ValidationAttemptFailed || failed.Attempt.ErrorCode != "queue_full" || failed.Attempt.JobID != "" {
		t.Fatalf("failed admission attempt was not recorded accurately: %+v", failed.Attempt)
	}
	attempts, err := validationRepository.ListAttempts(ctx, experimentID, manifest.EvaluationID)
	if err != nil || len(attempts) != 1 {
		t.Fatalf("failed admission history=(%+v,%v), want one durable attempt", attempts, err)
	}

	service, err := NewPostgresValidationEvaluationDispatchService(pool, jobs.DefaultMaxPendingJobs)
	if err != nil {
		t.Fatal(err)
	}
	request.CreatedAt = createdAt.Add(4 * time.Minute)
	accepted, err := service.Submit(ctx, request)
	if err != nil {
		t.Fatalf("submit validation evaluation: %v", err)
	}
	if !accepted.Created || accepted.Attempt.AttemptNumber != 2 ||
		accepted.Attempt.Outcome != domain.ValidationAttemptAccepted || accepted.Attempt.JobID != accepted.Job.ID {
		t.Fatalf("accepted dispatch has incorrect immutable binding: %+v", accepted)
	}
	if accepted.Job.JobType != ValidationEvaluationExecuteJobType ||
		accepted.Job.SchemaVersion != ValidationEvaluationExecuteJobSchema ||
		accepted.Job.CorrelationID != experimentID ||
		!validValidationEvaluationQueueBinding(accepted.Job, experimentID, manifest.EvaluationID, 2) {
		t.Fatalf("queue job is not a strict reference-only evaluation envelope: %+v", accepted.Job)
	}
	if len(accepted.Job.Payload) != 3 {
		t.Fatalf("queue payload contains non-reference fields: %+v", accepted.Job.Payload)
	}

	replayed, err := service.Submit(ctx, request)
	if err != nil {
		t.Fatalf("replay accepted dispatch: %v", err)
	}
	if replayed.Created || replayed.Job.ID != accepted.Job.ID || replayed.Attempt.Fingerprint != accepted.Attempt.Fingerprint {
		t.Fatalf("accepted replay created duplicate work: first=%+v replay=%+v", accepted, replayed)
	}
	attempts, err = validationRepository.ListAttempts(ctx, experimentID, manifest.EvaluationID)
	if err != nil {
		t.Fatal(err)
	}
	if len(attempts) != 2 || attempts[0].Outcome != domain.ValidationAttemptFailed ||
		attempts[1].Outcome != domain.ValidationAttemptAccepted || attempts[1].JobID != accepted.Job.ID {
		t.Fatalf("persisted attempt history is incomplete or unbound: %+v", attempts)
	}
	var queued int
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM cip.compute_jobs WHERE job_type=$1 AND correlation_id=$2",
		ValidationEvaluationExecuteJobType, experimentID).Scan(&queued); err != nil {
		t.Fatal(err)
	}
	if queued != 1 {
		t.Fatalf("persisted validation queue job count=%d, want 1", queued)
	}
}

func validationDispatchPlan(t *testing.T) domain.Plan {
	t.Helper()
	minimum, maximum := 1.0, 10.0
	definition := strategy.Definition{
		Identity: backtest.StrategyIdentity{ID: "cip.test.validation-dispatch", Version: 1},
		Name: "Validation Dispatch Test", Hypothesis: "Exercise immutable evaluation admission only.",
		MarketTypes: []string{"spot"}, Directions: []string{"long"}, Timeframes: []string{"1h"},
		Parameters: []strategy.ParameterDefinition{
			{Name: "window", Type: strategy.ParameterInteger, Required: true, Minimum: &minimum, Maximum: &maximum},
		},
		RequiredData: []strategy.DataRequirement{{ID: "ohlcv", Description: "Finalized OHLCV", Finality: "finalized", Quality: "trusted"}},
		SignalAvailability: "After confirmation.", EntrySemantics: "Next open.",
		StopSemantics: "Structural.", InvalidationSemantics: "Structure invalidation.",
		ExitSemantics: "Fixed risk multiple.", UnsupportedBehavior: "Reject unsupported inputs.",
		ImplementationID: "cip.test.validation-dispatch.v1",
	}
	input := backtest.BacktestReproducibilityInput{
		Strategy: backtest.StrategyConfiguration{
			Identity: definition.Identity, ImplementationID: definition.ImplementationID,
			Parameters: json.RawMessage(`{}`),
		},
		Dataset: backtest.DatasetIdentity{
			ID: "validation-dispatch-dataset-" + submissionUUID(t), ProviderID: "binance",
			Fingerprint: backtest.FingerprintDataset([]byte(submissionUUID(t))),
		},
		Scopes: []backtest.InstrumentScope{{InstrumentID: "BTCUSDT", VenueID: "binance", MarketType: "spot", Timeframe: "1h"}},
		Range: backtest.EvaluationRange{
			Start: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
			End: time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC),
		},
		UniversePolicy: "fixed-universe-v1", Execution: backtest.DefaultExecutionPolicy(),
		Portfolio: backtest.PortfolioConfig{
			QuoteCurrency: "USDT", InitialCash: "10000", MaxOpenPositions: 1,
			Sizing: backtest.PositionSizingPolicy{
				Method: "fixed_risk", RiskBudgetBPS: 100, MaxNotionalBPS: 10000,
				QuantityStep: "0.000001", MinimumQuantity: "0.000001",
			},
		},
		TradingCosts: backtest.DefaultTradingCostPolicy(), CarryCosts: backtest.DefaultCarryCostPolicy(),
		EngineVersion: backtest.BacktestEngineVersionV1, Performance: backtest.DefaultPerformancePolicy(),
	}
	plan, err := domain.BuildPlan(definition, input, []domain.ParameterGridDimension{
		{Name: "window", Values: []json.RawMessage{json.RawMessage("3"), json.RawMessage("5")}},
	}, 100, domain.DefaultResourceLimits())
	if err != nil {
		t.Fatalf("build validation dispatch experiment plan: %v", err)
	}
	return plan
}

func validationDispatchProtocol(t *testing.T, input backtest.BacktestReproducibilityInput) domain.ValidationProtocol {
	t.Helper()
	start, end := input.Range.Start, input.Range.End
	duration := end.Sub(start)
	boundary := func(n int64) time.Time { return start.Add(time.Duration(int64(duration) * n / 10)) }
	rangeOf := func(a, b int64) backtest.EvaluationRange {
		return backtest.EvaluationRange{Start: boundary(a), End: boundary(b)}
	}
	protocol, err := domain.BuildValidationProtocol(
		input,
		domain.EvaluationWindow{ID: "development", Range: rangeOf(0, 1)},
		domain.EvaluationWindow{ID: "validation", Range: rangeOf(1, 2)},
		[]domain.WalkForwardEvaluationWindow{
			{ID: "wf-01", TrainingRange: rangeOf(2, 4), ValidationRange: rangeOf(4, 5), TestRange: rangeOf(5, 6)},
			{ID: "wf-02", TrainingRange: rangeOf(2, 6), ValidationRange: rangeOf(6, 7), TestRange: rangeOf(7, 8)},
		},
		domain.EvaluationWindow{ID: "final_test", Range: rangeOf(8, 10)},
	)
	if err != nil {
		t.Fatalf("build validation dispatch protocol: %v", err)
	}
	return protocol
}

var _ = fmt.Sprintf
