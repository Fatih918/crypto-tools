package experiment

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	domain "github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
	"github.com/jackc/pgx/v5/pgxpool"
)

type testExecutionPlanReader interface {
	Get(context.Context, string) (domain.Plan, error)
}

type testExecutionSelectionReader interface {
	Get(context.Context, string, string) (domain.SelectionArtifact, error)
}

type testExecutionStore interface {
	Store(context.Context, string, domain.TestPartitionExecution, time.Time) (bool, error)
	Get(context.Context, string, string) (domain.TestPartitionExecution, error)
}

type TestPartitionExecutionRequest struct {
	ExperimentID        string
	ArtifactFingerprint string
	CreatedAt           time.Time
}

type TestPartitionExecutionService struct {
	plans      testExecutionPlanReader
	selections testExecutionSelectionReader
	executions testExecutionStore
}

func NewTestPartitionExecutionService(pool *pgxpool.Pool) (*TestPartitionExecutionService, error) {
	if pool == nil {
		return nil, errors.New("PostgreSQL pool is required")
	}
	plans, err := database.NewExperimentRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize experiment plan repository: %w", err)
	}
	selections, err := database.NewExperimentSelectionRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize frozen selection repository: %w", err)
	}
	executions, err := database.NewExperimentTestPartitionExecutionRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize test execution repository: %w", err)
	}
	return NewTestPartitionExecutionServiceWithRepositories(plans, selections, executions)
}

func NewTestPartitionExecutionServiceWithRepositories(
	plans testExecutionPlanReader,
	selections testExecutionSelectionReader,
	executions testExecutionStore,
) (*TestPartitionExecutionService, error) {
	if plans == nil || selections == nil || executions == nil {
		return nil, errors.New("plan, frozen selection and test execution repositories are required")
	}
	return &TestPartitionExecutionService{plans: plans, selections: selections, executions: executions}, nil
}

// Create requires an integrity-verified persisted artifact read-back before
// deriving and persisting the single final-test identity. It never resolves
// candles, queries market data, dispatches work, or starts a backtest.
func (s *TestPartitionExecutionService) Create(
	ctx context.Context,
	request TestPartitionExecutionRequest,
) (domain.TestPartitionExecution, bool, error) {
	if s == nil || s.plans == nil || s.selections == nil || s.executions == nil {
		return domain.TestPartitionExecution{}, false, errors.New("test partition execution service is not initialized")
	}
	if strings.TrimSpace(request.ExperimentID) != request.ExperimentID || request.ExperimentID == "" ||
		strings.TrimSpace(request.ArtifactFingerprint) != request.ArtifactFingerprint ||
		len(request.ArtifactFingerprint) != 64 || request.CreatedAt.IsZero() || request.CreatedAt.Location() != time.UTC {
		return domain.TestPartitionExecution{}, false, fmt.Errorf("%w: canonical experiment ID, artifact fingerprint and UTC creation time are required", ErrInvalidTestPartitionExecutionRequest)
	}

	// This repository read validates the persisted artifact, plan and every
	// referenced train/validation M13 result before test identity construction.
	artifact, err := s.selections.Get(ctx, request.ExperimentID, request.ArtifactFingerprint)
	if err != nil {
		return domain.TestPartitionExecution{}, false, fmt.Errorf("read back integrity-verified frozen selection artifact: %w", err)
	}
	plan, err := s.plans.Get(ctx, request.ExperimentID)
	if err != nil {
		return domain.TestPartitionExecution{}, false, fmt.Errorf("load immutable experiment plan: %w", err)
	}
	execution, _, err := domain.BuildTestPartitionExecution(plan, artifact)
	if err != nil {
		return domain.TestPartitionExecution{}, false, fmt.Errorf("build frozen test partition identity: %w", err)
	}
	created, err := s.executions.Store(ctx, request.ExperimentID, execution, request.CreatedAt)
	if err != nil {
		return domain.TestPartitionExecution{}, false, fmt.Errorf("persist immutable test partition identity: %w", err)
	}
	return execution, created, nil
}

func (s *TestPartitionExecutionService) Get(
	ctx context.Context,
	experimentID, executionID string,
) (domain.TestPartitionExecution, error) {
	if s == nil || s.executions == nil {
		return domain.TestPartitionExecution{}, errors.New("test partition execution service is not initialized")
	}
	return s.executions.Get(ctx, experimentID, executionID)
}

var ErrInvalidTestPartitionExecutionRequest = errors.New("invalid test partition execution request")
