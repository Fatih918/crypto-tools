package experiment

import (
	"strings"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
)

func walkForwardIdentity() WalkForwardIdentity {
	return WalkForwardIdentity{
		DatasetFingerprint:       strings.Repeat("a", 64),
		StrategyFingerprint:      strings.Repeat("b", 64),
		EngineVersion:            "m13-engine-v1",
		MetricVersion:            "metrics-v1",
		ExecutionCostFingerprint: strings.Repeat("c", 64),
	}
}

func walkForwardRange(start time.Time, hours int) backtest.EvaluationRange {
	return backtest.EvaluationRange{Start: start.UTC(), End: start.UTC().Add(time.Duration(hours) * time.Hour)}
}

func walkForwardSpec(mode WalkForwardMode, window, step time.Duration) WalkForwardSpec {
	return WalkForwardSpec{
		Mode: mode, WindowDuration: window, StepDuration: step,
		Ratios:       DefaultSplitRatios(),
		PurgeEmbargo: PurgeEmbargoPolicy{PurgeDuration: 4 * time.Hour, EmbargoDuration: 4 * time.Hour},
	}
}

func TestBuildWalkForwardScheduleRollingProducesStableDisjointTestWindows(t *testing.T) {
	start := time.Date(2026, time.January, 5, 0, 0, 0, 0, time.UTC)
	scopes := []backtest.InstrumentScope{splitScope("BTCUSDT", "1h"), splitScope("ETHUSDT", "4h")}
	spec := walkForwardSpec(WalkForwardRolling, 400*time.Hour, 80*time.Hour)
	first, err := BuildWalkForwardSchedule(walkForwardIdentity(), walkForwardRange(start, 1000), scopes, spec)
	if err != nil {
		t.Fatalf("build rolling schedule: %v", err)
	}
	second, err := BuildWalkForwardSchedule(walkForwardIdentity(), walkForwardRange(start, 1000), []backtest.InstrumentScope{scopes[1], scopes[0]}, spec)
	if err != nil {
		t.Fatalf("build reordered rolling schedule: %v", err)
	}
	if first.Fingerprint == "" || first.Fingerprint != second.Fingerprint {
		t.Fatalf("schedule fingerprint is missing or scope-order dependent: %q != %q", first.Fingerprint, second.Fingerprint)
	}
	if len(first.Windows) != 8 || len(first.Skipped) != 1 {
		t.Fatalf("windows/skipped = %d/%d, want 8/1", len(first.Windows), len(first.Skipped))
	}
	for i, window := range first.Windows {
		if window.Index != i || window.ID == "" || window.Split.Fingerprint == "" || window.LeakageSafeSplit.Fingerprint == "" {
			t.Fatalf("window %d identity is incomplete: %+v", i, window)
		}
		if i > 0 && window.Split.Partitions[2].Range.Start.Before(first.Windows[i-1].Split.Partitions[2].Range.End) {
			t.Fatalf("test range %d overlaps previous test range", i)
		}
	}
	if first.Skipped[0].Reason != "insufficient_history_for_full_window" {
		t.Fatalf("skipped reason = %q", first.Skipped[0].Reason)
	}
}

func TestBuildWalkForwardScheduleAnchoredWindowsExpandFromFixedStart(t *testing.T) {
	start := time.Date(2026, time.January, 5, 0, 0, 0, 0, time.UTC)
	schedule, err := BuildWalkForwardSchedule(
		walkForwardIdentity(), walkForwardRange(start, 1000),
		[]backtest.InstrumentScope{splitScope("BTCUSDT", "1h")},
		walkForwardSpec(WalkForwardAnchored, 400*time.Hour, 160*time.Hour),
	)
	if err != nil {
		t.Fatalf("build anchored schedule: %v", err)
	}
	if len(schedule.Windows) != 4 || len(schedule.Skipped) != 1 {
		t.Fatalf("windows/skipped = %d/%d, want 4/1", len(schedule.Windows), len(schedule.Skipped))
	}
	for i, window := range schedule.Windows {
		if !window.Range.Start.Equal(start) {
			t.Fatalf("anchored window %d start moved: %s", i, window.Range.Start)
		}
		if i > 0 && !window.Range.End.After(schedule.Windows[i-1].Range.End) {
			t.Fatalf("anchored window %d did not expand", i)
		}
	}
}

func TestBuildWalkForwardScheduleReportsInsufficientHistory(t *testing.T) {
	start := time.Date(2026, time.January, 5, 0, 0, 0, 0, time.UTC)
	schedule, err := BuildWalkForwardSchedule(
		walkForwardIdentity(), walkForwardRange(start, 200),
		[]backtest.InstrumentScope{splitScope("BTCUSDT", "1h")},
		walkForwardSpec(WalkForwardRolling, 400*time.Hour, 60*time.Hour),
	)
	if err != nil {
		t.Fatalf("build insufficient-history schedule: %v", err)
	}
	if len(schedule.Windows) != 0 || len(schedule.Skipped) != 1 || schedule.Skipped[0].Reason != "insufficient_history_for_full_window" {
		t.Fatalf("insufficient history was not explicitly represented: %+v", schedule)
	}
}

func TestBuildWalkForwardScheduleRejectsOverlappingTestRanges(t *testing.T) {
	start := time.Date(2026, time.January, 5, 0, 0, 0, 0, time.UTC)
	_, err := BuildWalkForwardSchedule(
		walkForwardIdentity(), walkForwardRange(start, 600),
		[]backtest.InstrumentScope{splitScope("BTCUSDT", "1h")},
		walkForwardSpec(WalkForwardRolling, 400*time.Hour, 28*time.Hour),
	)
	if err == nil || !strings.Contains(err.Error(), "test ranges overlap") {
		t.Fatalf("overlapping test ranges error = %v", err)
	}
}

func TestBuildWalkForwardScheduleRejectsUnalignedDurationsAndInvalidIdentity(t *testing.T) {
	start := time.Date(2026, time.January, 5, 0, 0, 0, 0, time.UTC)
	scopes := []backtest.InstrumentScope{splitScope("BTCUSDT", "4h")}
	spec := walkForwardSpec(WalkForwardRolling, 400*time.Hour, 60*time.Hour)
	spec.StepDuration = time.Hour
	if _, err := BuildWalkForwardSchedule(walkForwardIdentity(), walkForwardRange(start, 1000), scopes, spec); err == nil {
		t.Fatal("expected timeframe alignment error")
	}
	identity := walkForwardIdentity()
	identity.ExecutionCostFingerprint = "invalid"
	if _, err := BuildWalkForwardSchedule(identity, walkForwardRange(start, 1000), scopes, walkForwardSpec(WalkForwardRolling, 400*time.Hour, 80*time.Hour)); err == nil {
		t.Fatal("expected invalid execution-cost fingerprint error")
	}
}

func TestBuildWalkForwardScheduleRejectsChangedWindowFingerprint(t *testing.T) {
	start := time.Date(2026, time.January, 5, 0, 0, 0, 0, time.UTC)
	first, err := BuildWalkForwardSchedule(
		walkForwardIdentity(), walkForwardRange(start, 600),
		[]backtest.InstrumentScope{splitScope("BTCUSDT", "1h")},
		walkForwardSpec(WalkForwardRolling, 400*time.Hour, 80*time.Hour),
	)
	if err != nil {
		t.Fatal(err)
	}
	changedIdentity := walkForwardIdentity()
	changedIdentity.MetricVersion = "metrics-v2"
	second, err := BuildWalkForwardSchedule(
		changedIdentity, walkForwardRange(start, 600),
		[]backtest.InstrumentScope{splitScope("BTCUSDT", "1h")},
		walkForwardSpec(WalkForwardRolling, 400*time.Hour, 80*time.Hour),
	)
	if err != nil {
		t.Fatal(err)
	}
	if first.Fingerprint == second.Fingerprint || first.Windows[0].ID == second.Windows[0].ID {
		t.Fatal("metric version change did not change immutable schedule identity")
	}
	changedSpec := walkForwardSpec(WalkForwardRolling, 400*time.Hour, 100*time.Hour)
	third, err := BuildWalkForwardSchedule(
		walkForwardIdentity(), walkForwardRange(start, 600),
		[]backtest.InstrumentScope{splitScope("BTCUSDT", "1h")}, changedSpec,
	)
	if err != nil {
		t.Fatal(err)
	}
	if first.Windows[0].ID == third.Windows[0].ID {
		t.Fatal("step duration change did not change immutable window identity")
	}
}

func TestValidateWalkForwardScheduleRejectsMutatedWindowPayload(t *testing.T) {
	start := time.Date(2026, time.January, 5, 0, 0, 0, 0, time.UTC)
	schedule, err := BuildWalkForwardSchedule(
		walkForwardIdentity(), walkForwardRange(start, 600),
		[]backtest.InstrumentScope{splitScope("BTCUSDT", "1h")},
		walkForwardSpec(WalkForwardRolling, 400*time.Hour, 80*time.Hour),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateWalkForwardSchedule(schedule); err != nil {
		t.Fatalf("valid schedule rejected: %v", err)
	}
	schedule.Windows[0].Split.Partitions[0].CandleCount++
	if err := ValidateWalkForwardSchedule(schedule); err == nil {
		t.Fatal("mutated window payload passed schedule fingerprint validation")
	}
}
