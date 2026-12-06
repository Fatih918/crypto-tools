package intelligence

import (
	"testing"
	"time"
)

func TestEvaluateLiquidityFreshnessFresh(t *testing.T) {
	window := validLiquidityWindow()
	asOf := window.To.Add(10 * time.Minute)
	window.Provenance.ObservedAt = asOf.Add(-2 * time.Minute)
	window.Provenance.RetrievedAt = asOf.Add(-time.Minute)
	got, err := EvaluateLiquidityFreshness(window, LiquidityFreshnessPolicy{
		AsOf: asOf, MaxSourceAge: 5 * time.Minute,
		MaxRetrievalAge: 2 * time.Minute, MaxCandleAge: 15 * time.Minute,
	})
	if err != nil {
		t.Fatalf("EvaluateLiquidityFreshness() error = %v", err)
	}
	if got.Status != LiquidityFreshnessFresh {
		t.Fatalf("status = %q, want fresh", got.Status)
	}
	if !got.HasLatestCandle || got.LatestCandleCloseAt != window.To {
		t.Fatalf("latest candle close = %s, want %s", got.LatestCandleCloseAt, window.To)
	}
	if got.LatestCandleAge != 10*time.Minute {
		t.Fatalf("latest candle age = %s, want 10m", got.LatestCandleAge)
	}
}

func TestEvaluateLiquidityFreshnessStaleBySourceObservation(t *testing.T) {
	window := validLiquidityWindow()
	asOf := window.To.Add(10 * time.Minute)
	window.Provenance.ObservedAt = asOf.Add(-time.Hour)
	window.Provenance.RetrievedAt = asOf.Add(-time.Minute)
	got, err := EvaluateLiquidityFreshness(window, LiquidityFreshnessPolicy{
		AsOf: asOf, MaxSourceAge: 5 * time.Minute,
		MaxRetrievalAge: 2 * time.Minute, MaxCandleAge: time.Hour,
	})
	if err != nil {
		t.Fatalf("EvaluateLiquidityFreshness() error = %v", err)
	}
	if got.Status != LiquidityFreshnessStale {
		t.Fatalf("status = %q, want stale", got.Status)
	}
}

func TestEvaluateLiquidityFreshnessStaleByLatestCandle(t *testing.T) {
	window := validLiquidityWindow()
	asOf := window.To.Add(time.Hour)
	window.Provenance.ObservedAt = asOf.Add(-time.Minute)
	window.Provenance.RetrievedAt = asOf.Add(-time.Minute)
	got, err := EvaluateLiquidityFreshness(window, LiquidityFreshnessPolicy{
		AsOf: asOf, MaxSourceAge: 5 * time.Minute,
		MaxRetrievalAge: 5 * time.Minute, MaxCandleAge: 15 * time.Minute,
	})
	if err != nil {
		t.Fatalf("EvaluateLiquidityFreshness() error = %v", err)
	}
	if got.Status != LiquidityFreshnessStale {
		t.Fatalf("status = %q, want stale", got.Status)
	}
}

func TestEvaluateLiquidityFreshnessRejectsFutureTimestamps(t *testing.T) {
	window := validLiquidityWindow()
	asOf := window.To.Add(time.Minute)
	window.Provenance.ObservedAt = asOf.Add(time.Second)
	window.Provenance.RetrievedAt = asOf.Add(time.Second)
	_, err := EvaluateLiquidityFreshness(window, LiquidityFreshnessPolicy{
		AsOf: asOf, MaxSourceAge: time.Minute,
		MaxRetrievalAge: time.Minute, MaxCandleAge: time.Minute,
	})
	if err == nil {
		t.Fatal("EvaluateLiquidityFreshness() error = nil, want future timestamp rejection")
	}
}

func TestEvaluateLiquidityFreshnessRejectsCandleClosingAfterAsOf(t *testing.T) {
	window := validLiquidityWindow()
	asOf := window.To.Add(-time.Second)
	window.Provenance.ObservedAt = asOf.Add(-time.Minute)
	window.Provenance.RetrievedAt = asOf.Add(-time.Second)
	_, err := EvaluateLiquidityFreshness(window, LiquidityFreshnessPolicy{
		AsOf: asOf, MaxSourceAge: time.Minute,
		MaxRetrievalAge: time.Minute, MaxCandleAge: time.Minute,
	})
	if err == nil {
		t.Fatal("EvaluateLiquidityFreshness() error = nil, want incomplete candle rejection")
	}
}

func TestEvaluateLiquidityFreshnessUnknownWithoutCandles(t *testing.T) {
	window := validLiquidityWindow()
	window.Candles = nil
	asOf := window.To.Add(time.Minute)
	window.Provenance.ObservedAt = asOf.Add(-time.Second)
	window.Provenance.RetrievedAt = asOf.Add(-time.Second)
	got, err := EvaluateLiquidityFreshness(window, LiquidityFreshnessPolicy{
		AsOf: asOf, MaxSourceAge: time.Minute,
		MaxRetrievalAge: time.Minute, MaxCandleAge: time.Minute,
	})
	if err != nil {
		t.Fatalf("EvaluateLiquidityFreshness() error = %v", err)
	}
	if got.Status != LiquidityFreshnessUnknown || got.HasLatestCandle {
		t.Fatalf("result = %+v, want unknown without latest candle", got)
	}
}

func TestEvaluateLiquidityFreshnessRequiresPositivePolicy(t *testing.T) {
	window := validLiquidityWindow()
	asOf := window.To.Add(time.Minute)
	_, err := EvaluateLiquidityFreshness(window, LiquidityFreshnessPolicy{AsOf: asOf})
	if err == nil {
		t.Fatal("EvaluateLiquidityFreshness() error = nil, want invalid policy")
	}
}
