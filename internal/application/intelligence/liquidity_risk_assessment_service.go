package intelligenceapp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Fatih918/crypto-tools/internal/intelligence"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
)

// LiquidityWindowLoader supplies a bounded window of persisted market data.
type LiquidityWindowLoader interface {
	LoadWindow(context.Context, LiquidityWindowRequest) (intelligence.LiquidityWindow, error)
}

// RiskAssessmentCreator evaluates and persists an immutable assessment snapshot.
type RiskAssessmentCreator interface {
	Create(context.Context, database.RiskAssessmentSnapshotInput) (database.StoredRiskAssessmentSnapshot, error)
}

// LiquidityRiskAssessmentRequest composes one source's liquidity capability,
// persisted observations, caller-owned policy, and immutable snapshot identity.
type LiquidityRiskAssessmentRequest struct {
	SnapshotID       string
	AssetID          string
	GeneratedAt      time.Time
	Policy           intelligence.RiskAssessmentPolicy
	Source           intelligence.SourceDescriptor
	Capability       intelligence.CapabilityDeclaration
	Window           LiquidityWindowRequest
	FreshnessPolicy  intelligence.LiquidityFreshnessPolicy
	EvidenceIDPrefix string
	SeverityPolicy   intelligence.LiquidityMetricSeverityPolicy
}

// LiquidityRiskAssessmentResult retains the mapping used to create the snapshot
// so callers can inspect exact venue-activity coverage and freshness outcomes.
type LiquidityRiskAssessmentResult struct {
	Snapshot database.StoredRiskAssessmentSnapshot
	Mapping  intelligence.LiquidityAssessmentMapping
}

// LiquidityRiskAssessmentService composes persisted candles, capability-aware
// evidence mapping, deterministic evaluation, and append-only snapshot creation.
// It does not fetch providers or infer severity thresholds.
type LiquidityRiskAssessmentService struct {
	windows     LiquidityWindowLoader
	assessments RiskAssessmentCreator
}

func NewLiquidityRiskAssessmentService(
	windows LiquidityWindowLoader,
	assessments RiskAssessmentCreator,
) (*LiquidityRiskAssessmentService, error) {
	if windows == nil {
		return nil, errors.New("liquidity window loader is required")
	}
	if assessments == nil {
		return nil, errors.New("risk assessment creator is required")
	}
	return &LiquidityRiskAssessmentService{windows: windows, assessments: assessments}, nil
}

// Create loads observations only for a declared-supported source, maps either
// observed or explicitly unsupported evidence, and persists one risk snapshot.
// Asset/instrument association and all policy thresholds remain caller-owned.
func (s *LiquidityRiskAssessmentService) Create(
	ctx context.Context,
	request LiquidityRiskAssessmentRequest,
) (LiquidityRiskAssessmentResult, error) {
	var result LiquidityRiskAssessmentResult
	if s == nil || s.windows == nil || s.assessments == nil {
		return result, errors.New("liquidity risk assessment service is not initialized")
	}
	if ctx == nil {
		return result, fmt.Errorf("%w: context is required", ErrInvalidRiskAssessmentRequest)
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if strings.TrimSpace(request.SnapshotID) == "" ||
		strings.TrimSpace(request.AssetID) == "" ||
		request.SnapshotID != strings.TrimSpace(request.SnapshotID) ||
		request.AssetID != strings.TrimSpace(request.AssetID) ||
		request.GeneratedAt.IsZero() {
		return result, fmt.Errorf("%w: canonical snapshot id, asset id, and generated_at are required", ErrInvalidRiskAssessmentRequest)
	}
	if err := request.Policy.Validate(); err != nil {
		return result, fmt.Errorf("%w: policy: %v", ErrInvalidRiskAssessmentRequest, err)
	}
	if err := request.Source.Validate(); err != nil {
		return result, fmt.Errorf("%w: source descriptor: %v", intelligence.ErrInvalidLiquidityCapabilityMapping, err)
	}
	if err := request.Capability.Validate(); err != nil {
		return result, fmt.Errorf("%w: capability declaration: %v", intelligence.ErrInvalidLiquidityCapabilityMapping, err)
	}
	if request.Capability.Capability != intelligence.CapabilityMarketLiquidity {
		return result, fmt.Errorf("%w: declaration must target %q", intelligence.ErrInvalidLiquidityCapabilityMapping, intelligence.CapabilityMarketLiquidity)
	}

	declaredSupported := false
	for _, capability := range request.Source.Capabilities {
		if capability == intelligence.CapabilityMarketLiquidity {
			declaredSupported = true
			break
		}
	}
	if request.Capability.Status == intelligence.CapabilitySupported && !declaredSupported {
		return result, fmt.Errorf("%w: supported declaration is absent from source descriptor", intelligence.ErrInvalidLiquidityCapabilityMapping)
	}
	if request.Capability.Status == intelligence.CapabilityUnsupported && declaredSupported {
		return result, fmt.Errorf("%w: unsupported declaration conflicts with source descriptor", intelligence.ErrInvalidLiquidityCapabilityMapping)
	}

	var window *intelligence.LiquidityWindow
	if request.Capability.Status == intelligence.CapabilitySupported {
		if request.Window.Provenance.SourceID != request.Source.ID {
			return result, fmt.Errorf("%w: requested window provenance must match source descriptor", intelligence.ErrInvalidLiquidityCapabilityMapping)
		}
		loaded, err := s.windows.LoadWindow(ctx, request.Window)
		if err != nil {
			return result, fmt.Errorf("load liquidity window: %w", err)
		}
		window = &loaded
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}

	mapping, err := intelligence.MapLiquiditySourceToRiskAssessments(
		request.Source,
		request.Capability,
		window,
		request.FreshnessPolicy,
		request.EvidenceIDPrefix,
		request.SeverityPolicy,
	)
	if err != nil {
		return result, err
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}

	snapshot, err := s.assessments.Create(ctx, database.RiskAssessmentSnapshotInput{
		ID: request.SnapshotID, AssetID: request.AssetID, GeneratedAt: request.GeneratedAt,
		Policy: request.Policy, Evidence: mapping.Evidence, Metrics: mapping.MetricAssessments,
	})
	if err != nil {
		return result, fmt.Errorf("persist liquidity risk assessment: %w", err)
	}
	return LiquidityRiskAssessmentResult{Snapshot: snapshot, Mapping: mapping}, nil
}
