package experiment

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	domainBacktest "github.com/Fatih918/crypto-tools/internal/backtest"
	domainExperiment "github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrInvalidTrialStart = errors.New("invalid experiment trial start")

type trialPlanReader interface {
	GetInTx(context.Context, pgx.Tx, string) (domainExperiment.Plan, error)
}

type trialAttemptStarter interface {
	ResolveTrialAttemptInTx(context.Context, pgx.Tx, string, string, int, string, time.Time) (database.TrialStartDecision, error)
	AppendRunningTrialEventInTx(context.Context, pgx.Tx, string, int, string, time.Time) error
}

type trialRunWriter interface {
	CreateInTx(context.Context, pgx.Tx, domainBacktest.BacktestRunManifest) error
	EnsureRunningInTx(context.Context, pgx.Tx, string, time.Time) error
	AssertInputFingerprintInTx(context.Context, pgx.Tx, string, string) error
}

type trialLeaseVerifier interface {
	AssertLeaseInTx(context.Context, pgx.Tx, string, string) error
}

type TrialStartRequest struct {
	ExperimentID string
	TrialID      string
	Ordinal      int
	JobID        string
	WorkerID     string
	StartedAt    time.Time
}

type TrialStart struct {
	ExperimentID      string
	TrialID           string
	Ordinal           int
	Attempt           int
	BacktestRunID     string
	InputFingerprint  string
	ReusedExistingRun bool
}

type TrialStartService struct {
	beginner interface {
		Begin(context.Context) (pgx.Tx, error)
	}
	plans  trialPlanReader
	trials trialAttemptStarter
	runs   trialRunWriter
	jobs   trialLeaseVerifier
}

func NewTrialStartService(pool *pgxpool.Pool) (*TrialStartService, error) {
	if pool == nil {
		return nil, errors.New("PostgreSQL pool is required")
	}
	plans, err := database.NewExperimentRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize experiment repository: %w", err)
	}
	runs, err := database.NewBacktestRunRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize backtest run repository: %w", err)
	}
	queue, err := jobs.NewRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize compute job repository: %w", err)
	}
	return NewTrialStartServiceWithRepositories(pool, plans, plans, runs, queue)
}

func NewTrialStartServiceWithRepositories(
	beginner interface {
		Begin(context.Context) (pgx.Tx, error)
	},
	plans trialPlanReader,
	trials trialAttemptStarter,
	runs trialRunWriter,
	queue trialLeaseVerifier,
) (*TrialStartService, error) {
	if beginner == nil || plans == nil || trials == nil || runs == nil || queue == nil {
		return nil, errors.New("transaction manager and all trial-start repositories are required")
	}
	return &TrialStartService{beginner: beginner, plans: plans, trials: trials, runs: runs, jobs: queue}, nil
}

// Start binds the currently leased trial job to one immutable M13 run. The
// queue lease, trial running event, run manifest, and M13 running event commit
// together. A retry after a committed start reuses the already-bound run ID.
func (s *TrialStartService) Start(ctx context.Context, request TrialStartRequest) (TrialStart, error) {
	if s == nil || s.beginner == nil || s.plans == nil || s.trials == nil || s.runs == nil || s.jobs == nil {
		return TrialStart{}, errors.New("experiment trial-start service is not initialized")
	}
	if strings.TrimSpace(request.ExperimentID) == "" ||
		strings.TrimSpace(request.TrialID) != request.TrialID || request.TrialID == "" ||
		request.Ordinal < 0 || strings.TrimSpace(request.JobID) == "" ||
		strings.TrimSpace(request.WorkerID) == "" ||
		request.StartedAt.IsZero() || request.StartedAt.Location() != time.UTC {
		return TrialStart{}, fmt.Errorf("%w: canonical IDs, non-negative ordinal and explicit UTC start time are required", ErrInvalidTrialStart)
	}

	tx, err := s.beginner.Begin(ctx)
	if err != nil {
		return TrialStart{}, fmt.Errorf("begin experiment trial start: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	// Lock order is queue lease -> trial -> M13 run, matching M13 finalizers'
	// queue -> run ordering and preventing stale workers from starting a trial.
	if err := s.jobs.AssertLeaseInTx(ctx, tx, request.JobID, request.WorkerID); err != nil {
		return TrialStart{}, fmt.Errorf("verify experiment trial queue lease: %w", err)
	}
	plan, err := s.plans.GetInTx(ctx, tx, request.ExperimentID)
	if err != nil {
		return TrialStart{}, fmt.Errorf("load immutable experiment plan: %w", err)
	}
	if request.Ordinal >= len(plan.Trials) || plan.Trials[request.Ordinal].Ordinal != request.Ordinal ||
		plan.Trials[request.Ordinal].ID != request.TrialID {
		return TrialStart{}, fmt.Errorf("%w: trial ID and ordinal do not match persisted plan", ErrInvalidTrialStart)
	}
	input, err := plan.InputForTrial(request.Ordinal)
	if err != nil {
		return TrialStart{}, fmt.Errorf("reconstruct immutable M13 trial input: %w", err)
	}
	if err := domainBacktest.ValidateBacktestEngineVersion(input.EngineVersion); err != nil {
		return TrialStart{}, fmt.Errorf("validate M13 engine version: %w", err)
	}
	if err := domainBacktest.ValidateCarryMarketSupport(input.Scopes, input.Portfolio); err != nil {
		return TrialStart{}, fmt.Errorf("validate M13 carry support: %w", err)
	}
	inputFingerprint, err := domainBacktest.FingerprintBacktestInput(input)
	if err != nil {
		return TrialStart{}, fmt.Errorf("fingerprint reconstructed M13 input: %w", err)
	}

	proposedRunID, err := newTrialRunID()
	if err != nil {
		return TrialStart{}, fmt.Errorf("generate M13 run ID: %w", err)
	}
	decision, err := s.trials.ResolveTrialAttemptInTx(
		ctx, tx, request.ExperimentID, request.TrialID, request.Ordinal, proposedRunID, request.StartedAt,
	)
	if err != nil {
		return TrialStart{}, fmt.Errorf("begin durable experiment trial attempt: %w", err)
	}
	if decision.Created {
		manifest := domainBacktest.BacktestRunManifest{
			SchemaVersion:    domainBacktest.BacktestRunManifestSchemaVersion,
			RunID:            decision.BacktestRunID,
			Input:            input,
			InputFingerprint: inputFingerprint,
			Status:           domainBacktest.BacktestRunQueued,
			CreatedAt:        request.StartedAt,
			Warnings:         []string{},
			MissingData:      []domainBacktest.BacktestMissingData{},
		}
		if err := s.runs.CreateInTx(ctx, tx, manifest); err != nil {
			return TrialStart{}, fmt.Errorf("persist M13 run manifest for trial: %w", err)
		}
		if err := s.trials.AppendRunningTrialEventInTx(ctx, tx, request.TrialID, decision.AttemptNumber, decision.BacktestRunID, request.StartedAt); err != nil {
			return TrialStart{}, fmt.Errorf("append running trial event after M13 manifest creation: %w", err)
		}
	}
	if err := s.runs.AssertInputFingerprintInTx(ctx, tx, decision.BacktestRunID, inputFingerprint); err != nil {
		return TrialStart{}, fmt.Errorf("verify M13 run matches immutable trial input: %w", err)
	}
	if err := s.runs.EnsureRunningInTx(ctx, tx, decision.BacktestRunID, request.StartedAt); err != nil {
		return TrialStart{}, fmt.Errorf("start M13 run under experiment trial lease: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return TrialStart{}, fmt.Errorf("commit atomic experiment trial start: %w", err)
	}
	return TrialStart{
		ExperimentID:      request.ExperimentID,
		TrialID:           request.TrialID,
		Ordinal:           request.Ordinal,
		Attempt:           decision.AttemptNumber,
		BacktestRunID:     decision.BacktestRunID,
		InputFingerprint:  inputFingerprint,
		ReusedExistingRun: !decision.Created,
	}, nil
}

func newTrialRunID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	raw[6] = (raw[6] & 0x0f) | 0x40
	raw[8] = (raw[8] & 0x3f) | 0x80
	encoded := make([]byte, 36)
	hex.Encode(encoded[0:8], raw[0:4])
	encoded[8] = '-'
	hex.Encode(encoded[9:13], raw[4:6])
	encoded[13] = '-'
	hex.Encode(encoded[14:18], raw[6:8])
	encoded[18] = '-'
	hex.Encode(encoded[19:23], raw[8:10])
	encoded[23] = '-'
	hex.Encode(encoded[24:36], raw[10:16])
	return string(encoded), nil
}
