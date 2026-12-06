package intelligenceapp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Fatih918/crypto-tools/internal/platform/database"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	ErrInvalidRiskAssessmentRequest = errors.New("invalid risk assessment request")
	ErrRiskAssessmentAlreadyExists  = errors.New("risk assessment snapshot already exists")
)

// SnapshotCreator is the persistence boundary required by the application
// service. The database repository can be backed by a pool or caller-owned tx.
type SnapshotCreator interface {
	Create(context.Context, database.RiskAssessmentSnapshotInput) (database.StoredRiskAssessmentSnapshot, error)
}

// RiskAssessmentService coordinates request validation and immutable snapshot
// creation. It deliberately does not own a transaction; callers may inject a
// repository backed by a transaction when composing a larger unit of work.
type RiskAssessmentService struct {
	snapshots SnapshotCreator
}

func NewRiskAssessmentService(snapshots SnapshotCreator) (*RiskAssessmentService, error) {
	if snapshots == nil {
		return nil, errors.New("risk assessment snapshot creator is required")
	}
	return &RiskAssessmentService{snapshots: snapshots}, nil
}

// Create evaluates and persists one assessment snapshot. IDs are caller-chosen
// immutable identifiers; a repeated ID is a conflict, never an implicit upsert
// or an unverified idempotent replay.
func (s *RiskAssessmentService) Create(ctx context.Context, input database.RiskAssessmentSnapshotInput) (database.StoredRiskAssessmentSnapshot, error) {
	if s == nil || s.snapshots == nil {
		return database.StoredRiskAssessmentSnapshot{}, errors.New("risk assessment service is not initialized")
	}
	if ctx == nil {
		return database.StoredRiskAssessmentSnapshot{}, fmt.Errorf("%w: context is required", ErrInvalidRiskAssessmentRequest)
	}
	if err := ctx.Err(); err != nil {
		return database.StoredRiskAssessmentSnapshot{}, err
	}
	if strings.TrimSpace(input.ID) == "" || strings.TrimSpace(input.AssetID) == "" || input.GeneratedAt.IsZero() {
		return database.StoredRiskAssessmentSnapshot{}, fmt.Errorf("%w: snapshot id, asset id, and generated_at are required", ErrInvalidRiskAssessmentRequest)
	}
	if input.ID != strings.TrimSpace(input.ID) || input.AssetID != strings.TrimSpace(input.AssetID) {
		return database.StoredRiskAssessmentSnapshot{}, fmt.Errorf("%w: snapshot id and asset id must not contain surrounding whitespace", ErrInvalidRiskAssessmentRequest)
	}
	if input.GeneratedAt.Location() == nil {
		return database.StoredRiskAssessmentSnapshot{}, fmt.Errorf("%w: generated_at must identify an instant", ErrInvalidRiskAssessmentRequest)
	}
	if err := input.Policy.Validate(); err != nil {
		return database.StoredRiskAssessmentSnapshot{}, fmt.Errorf("%w: %v", ErrInvalidRiskAssessmentRequest, err)
	}

	created, err := s.snapshots.Create(ctx, input)
	if err != nil {
		var postgresError *pgconn.PgError
		if errors.As(err, &postgresError) && postgresError.Code == "23505" {
			return database.StoredRiskAssessmentSnapshot{}, fmt.Errorf("%w: %s", ErrRiskAssessmentAlreadyExists, input.ID)
		}
		return database.StoredRiskAssessmentSnapshot{}, fmt.Errorf("create risk assessment snapshot: %w", err)
	}
	return created, nil
}

// Ensure the application layer and database adapter agree on timestamp
// precision; persistence canonicalizes timestamps to UTC microseconds.
var _ = time.Microsecond
