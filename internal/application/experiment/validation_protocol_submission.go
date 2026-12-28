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

type validationPlanReader interface {
	Get(context.Context, string) (domain.Plan, error)
}

type validationProtocolStore interface {
	StoreProtocol(context.Context, string, domain.ValidationProtocol, time.Time) (bool, error)
	GetProtocol(context.Context, string, string) (domain.ValidationProtocol, error)
	StoreManifest(context.Context, string, string, domain.ValidationEvaluationManifest, time.Time) (bool, error)
	GetManifest(context.Context, string, string) (domain.ValidationEvaluationManifest, error)
}

type ValidationProtocolCreateRequest struct {
	ExperimentID string
	Development  domain.EvaluationWindow
	Validation   domain.EvaluationWindow
	WalkForward  []domain.WalkForwardEvaluationWindow
	FinalTest    domain.EvaluationWindow
}

type ValidationManifestCreateRequest struct {
	ExperimentID        string
	ProtocolFingerprint string
	Role                domain.ValidationWindowRole
	WindowID            string
}

type ValidationEvaluationSubmissionRequest struct {
	ExperimentID        string
	ProtocolFingerprint string
	EvaluationID        string
	MaxAttempts         int
}

type ValidationEvaluationSubmission struct {
	Manifest domain.ValidationEvaluationManifest
	Dispatch ValidationEvaluationDispatch
	Created  bool
}

type ValidationProtocolSubmissionService struct {
	plans    validationPlanReader
	records  validationProtocolStore
	dispatch *ValidationEvaluationDispatchService
	now      func() time.Time
}

func NewPostgresValidationProtocolSubmissionService(pool *pgxpool.Pool, maxPendingJobs int64) (*ValidationProtocolSubmissionService, error) {
	if pool == nil {
		return nil, errors.New("PostgreSQL pool is required")
	}
	plans, err := database.NewExperimentRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize experiment plan repository: %w", err)
	}
	records, err := database.NewExperimentValidationRepository(pool)
	if err != nil {
		return nil, fmt.Errorf("initialize validation record repository: %w", err)
	}
	dispatch, err := NewPostgresValidationEvaluationDispatchService(pool, maxPendingJobs)
	if err != nil {
		return nil, fmt.Errorf("initialize validation evaluation dispatch: %w", err)
	}
	return NewValidationProtocolSubmissionService(plans, records, dispatch)
}

func NewValidationProtocolSubmissionService(
	plans validationPlanReader,
	records validationProtocolStore,
	dispatch *ValidationEvaluationDispatchService,
) (*ValidationProtocolSubmissionService, error) {
	if plans == nil || records == nil || dispatch == nil {
		return nil, errors.New("experiment plan reader, validation store and evaluation dispatch are required")
	}
	return &ValidationProtocolSubmissionService{plans: plans, records: records, dispatch: dispatch, now: func() time.Time { return time.Now().UTC() }}, nil
}

// CreateProtocol derives the immutable M13 base input from the persisted
// experiment plan. The caller can submit temporal windows only.
func (s *ValidationProtocolSubmissionService) CreateProtocol(ctx context.Context, request ValidationProtocolCreateRequest) (domain.ValidationProtocol, bool, error) {
	if s == nil || s.plans == nil || s.records == nil {
		return domain.ValidationProtocol{}, false, errors.New("validation protocol submission service is not initialized")
	}
	if !canonicalValidationExperimentID(request.ExperimentID) {
		return domain.ValidationProtocol{}, false, fmt.Errorf("%w: canonical experiment ID is required", domain.ErrInvalidExperiment)
	}
	plan, err := s.plans.Get(ctx, request.ExperimentID)
	if err != nil {
		return domain.ValidationProtocol{}, false, fmt.Errorf("read immutable experiment plan: %w", err)
	}
	protocol, err := domain.BuildValidationProtocol(
		plan.BaseInput, request.Development, request.Validation, request.WalkForward, request.FinalTest,
	)
	if err != nil {
		return domain.ValidationProtocol{}, false, err
	}
	created, err := s.records.StoreProtocol(ctx, request.ExperimentID, protocol, s.now().UTC())
	if err != nil {
		return domain.ValidationProtocol{}, false, fmt.Errorf("persist immutable validation protocol: %w", err)
	}
	return protocol, created, nil
}

// CreateManifest resolves the integrity-verified protocol and derives the
// complete evaluation manifest from one declared role/window. No M13 input or
// evaluation range is accepted from the caller.
func (s *ValidationProtocolSubmissionService) CreateManifest(ctx context.Context, request ValidationManifestCreateRequest) (domain.ValidationEvaluationManifest, bool, error) {
	if s == nil || s.records == nil {
		return domain.ValidationEvaluationManifest{}, false, errors.New("validation protocol submission service is not initialized")
	}
	if !canonicalValidationExperimentID(request.ExperimentID) || !isCanonicalValidationFingerprint(request.ProtocolFingerprint) {
		return domain.ValidationEvaluationManifest{}, false, fmt.Errorf("%w: canonical experiment ID and protocol fingerprint are required", ErrInvalidValidationDispatch)
	}
	protocol, err := s.records.GetProtocol(ctx, request.ExperimentID, request.ProtocolFingerprint)
	if err != nil {
		return domain.ValidationEvaluationManifest{}, false, fmt.Errorf("resolve immutable validation protocol: %w", err)
	}
	manifest, err := domain.BuildValidationEvaluationManifest(protocol, request.Role, request.WindowID)
	if err != nil {
		return domain.ValidationEvaluationManifest{}, false, fmt.Errorf("%w: derive evaluation manifest: %v", ErrInvalidValidationDispatch, err)
	}
	if err := validateM13ValidationInput(manifest); err != nil {
		return domain.ValidationEvaluationManifest{}, false, err
	}
	created, err := s.records.StoreManifest(ctx, request.ExperimentID, protocol.Fingerprint, manifest, s.now().UTC())
	if err != nil {
		return domain.ValidationEvaluationManifest{}, false, fmt.Errorf("persist immutable evaluation manifest: %w", err)
	}
	return manifest, created, nil
}

// SubmitEvaluation dispatches an already-persisted manifest. It verifies the
// manifest belongs to the protocol named by the route before atomic queue
// admission. Accepted replays return the original job.
func (s *ValidationProtocolSubmissionService) SubmitEvaluation(ctx context.Context, request ValidationEvaluationSubmissionRequest) (ValidationEvaluationSubmission, error) {
	if s == nil || s.records == nil || s.dispatch == nil {
		return ValidationEvaluationSubmission{}, errors.New("validation protocol submission service is not initialized")
	}
	if !canonicalValidationExperimentID(request.ExperimentID) || !isCanonicalValidationFingerprint(request.ProtocolFingerprint) ||
		!isCanonicalValidationEvaluationID(request.EvaluationID) {
		return ValidationEvaluationSubmission{}, fmt.Errorf("%w: canonical experiment, protocol and evaluation references are required", ErrInvalidValidationDispatch)
	}
	if request.MaxAttempts < 0 || request.MaxAttempts > 100 {
		return ValidationEvaluationSubmission{}, fmt.Errorf("%w: max attempts must be between zero and 100", ErrInvalidValidationDispatch)
	}
	manifest, err := s.records.GetManifest(ctx, request.ExperimentID, request.EvaluationID)
	if err != nil {
		return ValidationEvaluationSubmission{}, fmt.Errorf("resolve persisted validation evaluation manifest: %w", err)
	}
	if manifest.ProtocolFingerprint != request.ProtocolFingerprint {
		return ValidationEvaluationSubmission{}, fmt.Errorf("%w: evaluation manifest belongs to a different protocol", ErrInvalidValidationDispatch)
	}
	if err := validateM13ValidationInput(manifest); err != nil {
		return ValidationEvaluationSubmission{}, err
	}
	dispatch, err := s.dispatch.Submit(ctx, ValidationEvaluationDispatchRequest{
		ExperimentID: request.ExperimentID, EvaluationID: manifest.EvaluationID,
		CreatedAt: s.now().UTC(), MaxAttempts: request.MaxAttempts,
	})
	if err != nil {
		return ValidationEvaluationSubmission{}, fmt.Errorf("dispatch validation evaluation: %w", err)
	}
	return ValidationEvaluationSubmission{Manifest: manifest, Dispatch: dispatch, Created: dispatch.Created}, nil
}

func isCanonicalValidationFingerprint(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, character := range value {
		if !(character >= '0' && character <= '9' || character >= 'a' && character <= 'f') {
			return false
		}
	}
	return true
}

func isCanonicalValidationEvaluationID(value string) bool {
	const prefix = "evaluation_"
	return len(value) == len(prefix)+64 && strings.HasPrefix(value, prefix) &&
		isCanonicalValidationFingerprint(strings.TrimPrefix(value, prefix))
}
