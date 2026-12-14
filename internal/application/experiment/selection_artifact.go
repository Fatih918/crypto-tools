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

type selectionPlanReader interface {
	Get(context.Context, string) (domain.Plan, error)
}

type selectionArtifactStore interface {
	Store(context.Context, string, domain.SelectionArtifact, time.Time) (bool, error)
	Get(context.Context, string, string) (domain.SelectionArtifact, error)
}

type SelectionArtifactRequest struct {
	ExperimentID string
	Split        domain.LeakageSafeSplit
	Policy       domain.SelectionPolicy
	Candidates   []domain.TrialSelectionEvidence
	CreatedAt    time.Time
}

type SelectionArtifactService struct {
	plans     selectionPlanReader
	artifacts selectionArtifactStore
}

func NewSelectionArtifactService(pool *pgxpool.Pool) (*SelectionArtifactService, error) {
	if pool == nil {
		return nil, errors.New("PostgreSQL pool is required")
	}
	plans, err := database.NewExperimentRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize experiment plan repository: %w", err)
	}
	artifacts, err := database.NewExperimentSelectionRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize selection artifact repository: %w", err)
	}
	return NewSelectionArtifactServiceWithRepositories(plans, artifacts)
}

func NewSelectionArtifactServiceWithRepositories(
	plans selectionPlanReader,
	artifacts selectionArtifactStore,
) (*SelectionArtifactService, error) {
	if plans == nil || artifacts == nil {
		return nil, errors.New("experiment plan and selection artifact repositories are required")
	}
	return &SelectionArtifactService{plans: plans, artifacts: artifacts}, nil
}

// Persist builds the selection from complete train/validation evidence and
// stores its immutable compact artifact against the persisted experiment plan.
func (s *SelectionArtifactService) Persist(ctx context.Context, request SelectionArtifactRequest) (domain.SelectionArtifact, bool, error) {
	if s == nil || s.plans == nil || s.artifacts == nil {
		return domain.SelectionArtifact{}, false, errors.New("selection artifact service is not initialized")
	}
	if strings.TrimSpace(request.ExperimentID) != request.ExperimentID || request.ExperimentID == "" ||
		request.CreatedAt.IsZero() || request.CreatedAt.Location() != time.UTC {
		return domain.SelectionArtifact{}, false, fmt.Errorf("%w: experiment ID and explicit UTC creation time are required", ErrInvalidSelectionArtifactRequest)
	}
	plan, err := s.plans.Get(ctx, request.ExperimentID)
	if err != nil {
		return domain.SelectionArtifact{}, false, fmt.Errorf("load immutable experiment plan: %w", err)
	}
	artifact, err := domain.BuildSelectionArtifact(plan, request.Split, request.Policy, request.Candidates)
	if err != nil {
		return domain.SelectionArtifact{}, false, fmt.Errorf("build validated selection artifact: %w", err)
	}
	created, err := s.artifacts.Store(ctx, request.ExperimentID, artifact, request.CreatedAt)
	if err != nil {
		return domain.SelectionArtifact{}, false, fmt.Errorf("persist immutable selection artifact: %w", err)
	}
	return artifact, created, nil
}

func (s *SelectionArtifactService) Get(ctx context.Context, experimentID, artifactFingerprint string) (domain.SelectionArtifact, error) {
	if s == nil || s.artifacts == nil {
		return domain.SelectionArtifact{}, errors.New("selection artifact service is not initialized")
	}
	return s.artifacts.Get(ctx, experimentID, artifactFingerprint)
}

var ErrInvalidSelectionArtifactRequest = errors.New("invalid selection artifact request")
