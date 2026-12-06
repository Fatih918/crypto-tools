package intelligenceapp

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/intelligence"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
	"github.com/jackc/pgx/v5/pgconn"
)

type snapshotCreatorFunc func(context.Context, database.RiskAssessmentSnapshotInput) (database.StoredRiskAssessmentSnapshot, error)

func (f snapshotCreatorFunc) Create(ctx context.Context, input database.RiskAssessmentSnapshotInput) (database.StoredRiskAssessmentSnapshot, error) {
	return f(ctx, input)
}

func TestRiskAssessmentServiceCreateValidatesBeforePersistence(t *testing.T) {
	called := false
	service, err := NewRiskAssessmentService(snapshotCreatorFunc(func(context.Context, database.RiskAssessmentSnapshotInput) (database.StoredRiskAssessmentSnapshot, error) {
		called = true
		return database.StoredRiskAssessmentSnapshot{}, nil
	}))
	if err != nil {
		t.Fatalf("create service: %v", err)
	}

	tests := []struct {
		name  string
		input database.RiskAssessmentSnapshotInput
	}{
		{name: "missing id", input: validServiceInput()},
		{name: "missing asset", input: validServiceInput()},
		{name: "missing generated time", input: validServiceInput()},
		{name: "noncanonical id", input: validServiceInput()},
		{name: "invalid policy", input: validServiceInput()},
	}
	tests[0].input.ID = ""
	tests[1].input.AssetID = ""
	tests[2].input.GeneratedAt = time.Time{}
	tests[3].input.ID = " " + tests[3].input.ID
	tests[4].input.Policy = intelligence.RiskAssessmentPolicy{}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			called = false
			if _, err := service.Create(context.Background(), test.input); !errors.Is(err, ErrInvalidRiskAssessmentRequest) {
				t.Fatalf("Create() error = %v, want ErrInvalidRiskAssessmentRequest", err)
			}
			if called {
				t.Fatal("repository called for invalid request")
			}
		})
	}
}

func TestRiskAssessmentServiceCreateDelegatesAndReturnsSnapshot(t *testing.T) {
	input := validServiceInput()
	want := database.StoredRiskAssessmentSnapshot{ID: input.ID}
	called := false
	service, err := NewRiskAssessmentService(snapshotCreatorFunc(func(ctx context.Context, got database.RiskAssessmentSnapshotInput) (database.StoredRiskAssessmentSnapshot, error) {
		called = true
		if ctx == nil || got.ID != input.ID || got.AssetID != input.AssetID {
			t.Fatalf("unexpected delegated request: %+v", got)
		}
		return want, nil
	}))
	if err != nil {
		t.Fatalf("create service: %v", err)
	}

	got, err := service.Create(context.Background(), input)
	if err != nil {
		t.Fatalf("Create(): %v", err)
	}
	if !called || got.ID != want.ID {
		t.Fatalf("Create() = %+v, called=%v", got, called)
	}
}

func TestRiskAssessmentServiceCreateMapsDuplicateIDToConflict(t *testing.T) {
	service, err := NewRiskAssessmentService(snapshotCreatorFunc(func(context.Context, database.RiskAssessmentSnapshotInput) (database.StoredRiskAssessmentSnapshot, error) {
		return database.StoredRiskAssessmentSnapshot{}, &pgconn.PgError{Code: "23505", ConstraintName: "risk_assessments_pkey"}
	}))
	if err != nil {
		t.Fatalf("create service: %v", err)
	}
	_, err = service.Create(context.Background(), validServiceInput())
	if !errors.Is(err, ErrRiskAssessmentAlreadyExists) {
		t.Fatalf("Create() error = %v, want ErrRiskAssessmentAlreadyExists", err)
	}
}

func TestRiskAssessmentServiceCreatePreservesPersistenceErrors(t *testing.T) {
	want := errors.New("database unavailable")
	service, err := NewRiskAssessmentService(snapshotCreatorFunc(func(context.Context, database.RiskAssessmentSnapshotInput) (database.StoredRiskAssessmentSnapshot, error) {
		return database.StoredRiskAssessmentSnapshot{}, want
	}))
	if err != nil {
		t.Fatalf("create service: %v", err)
	}
	_, err = service.Create(context.Background(), validServiceInput())
	if !errors.Is(err, want) {
		t.Fatalf("Create() error = %v, want wrapped persistence error", err)
	}
}

func TestRiskAssessmentServiceCreateHonorsCanceledContext(t *testing.T) {
	called := false
	service, err := NewRiskAssessmentService(snapshotCreatorFunc(func(context.Context, database.RiskAssessmentSnapshotInput) (database.StoredRiskAssessmentSnapshot, error) {
		called = true
		return database.StoredRiskAssessmentSnapshot{}, nil
	}))
	if err != nil {
		t.Fatalf("create service: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = service.Create(ctx, validServiceInput())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Create() error = %v, want context.Canceled", err)
	}
	if called {
		t.Fatal("repository called after context cancellation")
	}
}

func TestNewRiskAssessmentServiceRequiresRepository(t *testing.T) {
	if _, err := NewRiskAssessmentService(nil); err == nil {
		t.Fatal("nil snapshot creator accepted")
	}
}

func validServiceInput() database.RiskAssessmentSnapshotInput {
	return database.RiskAssessmentSnapshotInput{
		ID:          "54000000-0000-4000-8000-000000000001",
		AssetID:     "53000000-0000-4000-8000-000000000001",
		GeneratedAt: time.Date(2026, 12, 6, 1, 2, 3, 0, time.UTC),
		Policy: intelligence.RiskAssessmentPolicy{
			Version: "policy-v1",
			Dimensions: []intelligence.RiskDimensionPolicy{{
				Dimension: intelligence.DimensionContract, WeightBPS: 10000,
				RequiredMetrics: []string{"metric"}, MinimumCoverageBPS: 10000,
			}},
			MinimumOverallCoverageBPS: 10000,
			SeverityPoints: intelligence.SeverityPoints{
				Informational: 0, Low: 2000, Medium: 4000, High: 7000, Critical: 10000,
			},
			UnavailableEvidence: intelligence.UnavailableEvidencePolicy{
				Missing:     intelligence.UnavailableExcludeFromDimensionScore,
				Stale:       intelligence.UnavailableExcludeFromDimensionScore,
				Unsupported: intelligence.UnavailableExcludeFromDimensionScore,
				Conflicted:  intelligence.UnavailableExcludeFromDimensionScore,
			},
		},
	}
}
