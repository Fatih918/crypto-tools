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

func researchComparisonPersistenceFixture(t *testing.T, plan experiment.Plan) experiment.ResearchComparisonReportArtifact {
	t.Helper()
	identity := experiment.ResearchComparisonIdentity{
		Strategy:                  plan.Strategy,
		ImplementationID:          plan.ImplementationID,
		DatasetFingerprint:        plan.DatasetFingerprint,
		ScopeFingerprint:          strings.Repeat("a", 64),
		UniversePolicyFingerprint: strings.Repeat("b", 64),
		ExecutionFingerprint:      strings.Repeat("c", 64),
		CostFingerprint:           strings.Repeat("d", 64),
		PortfolioFingerprint:      strings.Repeat("e", 64),
		EngineVersion:             plan.BaseInput.EngineVersion,
		MetricPolicy:              backtest.DefaultPerformancePolicy(),
	}
	identityFingerprint, err := identity.Fingerprint()
	if err != nil {
		t.Fatalf("fingerprint comparison identity: %v", err)
	}
	refs := []experiment.ResearchComparisonSource{
		{SourceID: "source-a", IdentityFingerprint: identityFingerprint, InputFingerprint: strings.Repeat("1", 64), ResultFingerprint: strings.Repeat("2", 64), EvidenceFingerprint: strings.Repeat("3", 64)},
		{SourceID: "source-b", IdentityFingerprint: identityFingerprint, InputFingerprint: strings.Repeat("4", 64), ResultFingerprint: strings.Repeat("5", 64), EvidenceFingerprint: strings.Repeat("6", 64)},
	}
	cohort, err := experiment.BuildResearchComparisonCohort(identity, refs)
	if err != nil {
		t.Fatalf("build comparison cohort: %v", err)
	}
	sources := []experiment.ResearchComparisonMetricsSource{
		{Source: refs[0], Metrics: backtest.PerformanceMetrics{
			Policy: identity.MetricPolicy, TradeMetricsStatus: backtest.MetricAvailable,
			TradeCount: 8, NetExpectancyPerTrade: "1.25", ProfitFactorStatus: backtest.MetricAvailable,
			ProfitFactor: "1.5", TotalReturnPercent: "12", MaxDrawdownPercent: "4",
			ExposurePercent: "20", BenchmarkStatus: backtest.MetricAvailable,
			BenchmarkReturnPercent: "5", ExcessReturnPercent: "7", AverageRealizedR: "0.75",
		}},
		{Source: refs[1], Metrics: backtest.PerformanceMetrics{
			Policy: identity.MetricPolicy, TradeMetricsStatus: backtest.MetricAvailable,
			TradeCount: 6, NetExpectancyPerTrade: "0.5", ProfitFactorStatus: backtest.MetricAvailable,
			ProfitFactor: "1.2", TotalReturnPercent: "-2", MaxDrawdownPercent: "8",
			ExposurePercent: "10", BenchmarkStatus: backtest.MetricAvailable,
			BenchmarkReturnPercent: "3", ExcessReturnPercent: "-5", AverageRealizedR: "0.25",
		}},
	}
	artifact, err := experiment.BuildResearchComparisonReportArtifact(identity, cohort, sources)
	if err != nil {
		t.Fatalf("build comparison report artifact: %v", err)
	}
	return artifact
}

func TestExperimentResearchComparisonReportRepositoryPostgresIntegration(t *testing.T) {
	databaseURL := os.Getenv("CIP_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("CIP_TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	pool, err := Open(ctx, PoolConfig{URL: databaseURL, MaxConns: 5, MinConns: 0, HealthTimeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("open integration database: %v", err)
	}
	defer pool.Close()
	if err := ApplyMigrations(ctx, pool); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}

	plan, _, _, _ := selectionRepositoryFixture(t)
	experimentID := integrationExperimentUUID(t)
	createdAt := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	plans, err := NewExperimentRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := plans.Create(ctx, experimentID, plan, createdAt); err != nil {
		t.Fatalf("persist parent experiment: %v", err)
	}

	artifact := researchComparisonPersistenceFixture(t, plan)
	repository, err := NewExperimentResearchComparisonReportRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	created, err := repository.Store(ctx, experimentID, artifact, createdAt.Add(time.Minute))
	if err != nil || !created {
		t.Fatalf("first report store = (%v, %v), want (true, nil)", created, err)
	}
	created, err = repository.Store(ctx, experimentID, artifact, createdAt.Add(2*time.Minute))
	if err != nil || created {
		t.Fatalf("idempotent report store = (%v, %v), want (false, nil)", created, err)
	}
	loaded, err := repository.Get(ctx, experimentID, artifact.Cohort.Fingerprint)
	if err != nil {
		t.Fatalf("integrity-read comparison report: %v", err)
	}
	if loaded.Fingerprint != artifact.Fingerprint || loaded.Cohort.Fingerprint != artifact.Cohort.Fingerprint ||
		loaded.Report.SourceCount != 2 || len(loaded.Report.Series) == 0 {
		t.Fatalf("loaded artifact differs from canonical report: %+v", loaded)
	}

	changedSources := append([]experiment.ResearchComparisonMetricsSource(nil), artifact.Sources...)
	changedSources[0].Metrics.TotalReturnPercent = "99"
	conflicting, err := experiment.BuildResearchComparisonReportArtifact(artifact.Identity, artifact.Cohort, changedSources)
	if err != nil {
		t.Fatalf("build conflicting report: %v", err)
	}
	if _, err := repository.Store(ctx, experimentID, conflicting, createdAt.Add(3*time.Minute)); !errors.Is(err, ErrResearchComparisonReportConflict) {
		t.Fatalf("conflicting report store error = %v, want ErrResearchComparisonReportConflict", err)
	}
	if _, err := repository.Get(ctx, experimentID, strings.Repeat("f", 64)); !errors.Is(err, ErrResearchComparisonReportNotFound) {
		t.Fatalf("missing report error = %v, want ErrResearchComparisonReportNotFound", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE cip.experiment_research_comparison_reports
		SET created_at=$1 WHERE experiment_id=$2 AND cohort_fingerprint=$3`,
		createdAt.Add(4*time.Minute), experimentID, artifact.Cohort.Fingerprint); err == nil {
		t.Fatal("immutable comparison report accepted UPDATE")
	}
}
