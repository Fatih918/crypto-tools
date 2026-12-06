package intelligence

import (
	"fmt"
	"math"
	"time"
)

type LiquidityFreshnessStatus string

const (
	LiquidityFreshnessUnknown LiquidityFreshnessStatus = "unknown"
	LiquidityFreshnessFresh   LiquidityFreshnessStatus = "fresh"
	LiquidityFreshnessStale   LiquidityFreshnessStatus = "stale"
)

// LiquidityFreshnessPolicy makes freshness thresholds explicit and keeps
// evaluation deterministic by requiring the caller to supply AsOf.
type LiquidityFreshnessPolicy struct {
	AsOf             time.Time
	MaxSourceAge     time.Duration
	MaxRetrievalAge  time.Duration
	MaxCandleAge     time.Duration
}

type LiquidityFreshness struct {
	Status              LiquidityFreshnessStatus
	SourceAge           time.Duration
	RetrievalAge        time.Duration
	LatestCandleCloseAt time.Time
	LatestCandleAge     time.Duration
	HasLatestCandle     bool
}

// EvaluateLiquidityFreshness evaluates source, retrieval, and completed-candle
// recency independently. It does not infer freshness from ingestion time alone.
func EvaluateLiquidityFreshness(window LiquidityWindow, policy LiquidityFreshnessPolicy) (LiquidityFreshness, error) {
	var result LiquidityFreshness
	if err := window.Validate(); err != nil {
		return result, err
	}
	if policy.AsOf.IsZero() || policy.MaxSourceAge <= 0 ||
		policy.MaxRetrievalAge <= 0 || policy.MaxCandleAge <= 0 {
		return result, fmt.Errorf("invalid liquidity freshness policy: as_of and all maximum ages must be positive")
	}
	asOf := policy.AsOf.UTC()
	observedAt := window.Provenance.ObservedAt.UTC()
	retrievedAt := window.Provenance.RetrievedAt.UTC()
	if observedAt.After(asOf) || retrievedAt.After(asOf) {
		return result, fmt.Errorf("liquidity freshness timestamps must not be after as_of")
	}

	result.SourceAge = asOf.Sub(observedAt)
	result.RetrievalAge = asOf.Sub(retrievedAt)
	if result.SourceAge > policy.MaxSourceAge || result.RetrievalAge > policy.MaxRetrievalAge {
		result.Status = LiquidityFreshnessStale
	}

	if len(window.Candles) == 0 {
		if result.Status != LiquidityFreshnessStale {
			result.Status = LiquidityFreshnessUnknown
		}
		return result, nil
	}

	latest := window.Candles[len(window.Candles)-1]
	interval := window.IntervalSeconds
	if interval > math.MaxInt64-latest.OpenTime.Unix() {
		return LiquidityFreshness{}, fmt.Errorf("latest candle close timestamp overflows")
	}
	closeAt := time.Unix(latest.OpenTime.Unix()+interval, 0).UTC()
	if closeAt.After(asOf) {
		return LiquidityFreshness{}, fmt.Errorf("latest final candle closes after as_of")
	}
	result.LatestCandleCloseAt = closeAt
	result.LatestCandleAge = asOf.Sub(closeAt)
	result.HasLatestCandle = true
	if result.SourceAge > policy.MaxSourceAge ||
		result.RetrievalAge > policy.MaxRetrievalAge ||
		result.LatestCandleAge > policy.MaxCandleAge {
		result.Status = LiquidityFreshnessStale
	} else {
		result.Status = LiquidityFreshnessFresh
	}
	return result, nil
}
