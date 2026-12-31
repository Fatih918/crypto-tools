package database

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/experiment"
)

func marketRegimeArtifactIntegrationFixture(t *testing.T, dataset string) experiment.MarketRegimeArtifact {
	t.Helper()
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	policy := experiment.MarketRegimePolicy{
		Version: experiment.MarketRegimePolicyVersion, LookbackBars: 3, MinimumBars: 3, BarIntervalSeconds: 3600,
		TrendThresholdPercent: "1", LowVolatilityMaximumPct: "2", HighVolatilityMinimumPct: "3",
		LowLiquidityMaximumQuote: "500", HighLiquidityMinimumQuote: "1000",
	}
	observations := []experiment.MarketRegimeObservation{
		{ClosedAt: start.Add(time.Hour), High: "101", Low: "99", Close: "100", QuoteVolume: "1000"},
		{ClosedAt: start.Add(2 * time.Hour), High: "102", Low: "100", Close: "101", QuoteVolume: "1200"},
		{ClosedAt: start.Add(3 * time.Hour), High: "103", Low: "101", Close: "102", QuoteVolume: "1400"},
	}
	classification, err := experiment.BuildMarketRegime(dataset, start.Add(3*time.Hour), observations, policy)
	if err != nil {
		t.Fatalf("build classification: %v", err)
	}
	artifact, err := experiment.BuildMarketRegimeArtifact("binance_spot", "BTCUSDT", "1h", classification)
	if err != nil {
		t.Fatalf("build artifact: %v", err)
	}
	return artifact
}

func TestExperimentMarketRegimeArtifactRepositoryPostgresIntegration(t *testing.T) {
	databaseURL := os.Getenv("CIP_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("CIP_TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	pool, err := Open(ctx, PoolConfig{URL: databaseURL, MaxConns: 4, MinConns: 0, HealthTimeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("open integration database: %v", err)
	}
	defer pool.Close()
	if err := ApplyMigrations(ctx, pool); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	repository, err := NewExperimentMarketRegimeArtifactRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	artifact := marketRegimeArtifactIntegrationFixture(t, strings.Repeat("a", 64))
	createdAt := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	created, err := repository.Store(ctx, artifact, createdAt)
	if err != nil || !created {
		t.Fatalf("first store = (%v,%v), want (true,nil)", created, err)
	}
	created, err = repository.Store(ctx, artifact, createdAt.Add(time.Minute))
	if err != nil || created {
		t.Fatalf("replay = (%v,%v), want (false,nil)", created, err)
	}
	loaded, err := repository.Get(ctx, artifact.ProviderID, artifact.InstrumentID, artifact.Timeframe, artifact.Fingerprint)
	if err != nil {
		t.Fatalf("integrity read: %v", err)
	}
	if loaded.Fingerprint != artifact.Fingerprint || loaded.DatasetFingerprint != artifact.DatasetFingerprint {
		t.Fatalf("loaded artifact differs from stored artifact: %+v", loaded)
	}
	listed, err := repository.ListForScope(ctx, artifact.ProviderID, artifact.InstrumentID, artifact.Timeframe,
		artifact.PolicyFingerprint, artifact.EvaluatedAt.Add(-time.Hour), artifact.EvaluatedAt.Add(time.Hour), 5)
	if err != nil || len(listed) != 1 || listed[0].Fingerprint != artifact.Fingerprint {
		t.Fatalf("ListForScope = (%+v,%v), want the single integrity-verified artifact", listed, err)
	}
	conflict := marketRegimeArtifactIntegrationFixture(t, strings.Repeat("b", 64))
	if _, err := repository.Store(ctx, conflict, createdAt.Add(2*time.Minute)); !errors.Is(err, ErrMarketRegimeArtifactConflict) {
		t.Fatalf("conflicting logical identity error = %v, want ErrMarketRegimeArtifactConflict", err)
	}
	if _, err := repository.Get(ctx, artifact.ProviderID, artifact.InstrumentID, artifact.Timeframe, strings.Repeat("f", 64)); !errors.Is(err, ErrMarketRegimeArtifactNotFound) {
		t.Fatalf("missing artifact error = %v, want ErrMarketRegimeArtifactNotFound", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE cip.experiment_market_regime_artifacts SET created_at=$1 WHERE artifact_fingerprint=$2`, createdAt.Add(3*time.Minute), artifact.Fingerprint); err == nil {
		t.Fatal("immutable market-regime artifact accepted UPDATE")
	}
}
