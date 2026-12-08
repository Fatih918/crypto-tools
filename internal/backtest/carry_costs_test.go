package backtest

import (
	"strings"
	"testing"
	"time"
)

func carryTestTime(hour int) time.Time {
	return time.Date(2026, 1, 1, hour, 0, 0, 0, time.UTC)
}

func TestDefaultCarryCostPolicyIsVersioned(t *testing.T) {
	policy := DefaultCarryCostPolicy()
	if err := policy.Validate(); err != nil {
		t.Fatalf("default carry policy invalid: %v", err)
	}
	policy.BorrowDayCountConvention = "act_360"
	if err := policy.Validate(); err == nil {
		t.Fatal("expected unsupported day-count convention to be rejected")
	}
}

func TestCalculateFundingCarryPositiveRateChargesLongAndCreditsShort(t *testing.T) {
	base := FundingCarryInput{
		InstrumentID: "BTCUSDT", PositionSide: OutcomeSideLong,
		Quantity: "2", MarkPrice: "100", FundingRate: "0.01",
		FundingAt: carryTestTime(8), RateAvailableAt: carryTestTime(7),
		SourceID: "provider-funding",
	}
	long, err := CalculateFundingCarry(DefaultCarryCostPolicy(), base)
	if err != nil {
		t.Fatalf("long funding calculation failed: %v", err)
	}
	if long.Cost != "2" {
		t.Fatalf("unexpected long funding debit: %s", long.Cost)
	}
	base.PositionSide = OutcomeSideShort
	short, err := CalculateFundingCarry(DefaultCarryCostPolicy(), base)
	if err != nil {
		t.Fatalf("short funding calculation failed: %v", err)
	}
	if short.Cost != "-2" {
		t.Fatalf("unexpected short funding credit: %s", short.Cost)
	}
}

func TestCalculateFundingCarryNegativeRateReversesCashFlow(t *testing.T) {
	input := FundingCarryInput{
		InstrumentID: "BTCUSDT", PositionSide: OutcomeSideLong,
		Quantity: "1", MarkPrice: "100", FundingRate: "-0.005",
		FundingAt: carryTestTime(8), RateAvailableAt: carryTestTime(7),
		SourceID: "provider-funding",
	}
	result, err := CalculateFundingCarry(DefaultCarryCostPolicy(), input)
	if err != nil {
		t.Fatalf("funding calculation failed: %v", err)
	}
	if result.Cost != "-0.5" {
		t.Fatalf("expected funding credit, got %s", result.Cost)
	}
}

func TestCalculateFundingCarryRejectsLookaheadAndNonCanonicalRate(t *testing.T) {
	input := FundingCarryInput{
		InstrumentID: "BTCUSDT", PositionSide: OutcomeSideLong,
		Quantity: "1", MarkPrice: "100", FundingRate: "0.01",
		FundingAt: carryTestTime(8), RateAvailableAt: carryTestTime(9),
		SourceID: "provider-funding",
	}
	if _, err := CalculateFundingCarry(DefaultCarryCostPolicy(), input); err == nil ||
		!strings.Contains(err.Error(), "before it was available") {
		t.Fatalf("expected lookahead rejection, got %v", err)
	}
	input.RateAvailableAt = carryTestTime(7)
	input.FundingRate = "0.010"
	if _, err := CalculateFundingCarry(DefaultCarryCostPolicy(), input); err == nil ||
		!strings.Contains(err.Error(), "canonical decimal") {
		t.Fatalf("expected non-canonical rate rejection, got %v", err)
	}
}

func TestCalculateBorrowCarryUsesACT365Fixed(t *testing.T) {
	input := BorrowCarryInput{
		InstrumentID: "BTCUSDT", PositionSide: OutcomeSideShort,
		Quantity: "2", MarkPrice: "100", AnnualizedRate: "0.365",
		StartAt: carryTestTime(0), EndAt: carryTestTime(24),
		RateAvailableAt: carryTestTime(0), SourceID: "provider-borrow",
	}
	result, err := CalculateBorrowCarry(DefaultCarryCostPolicy(), input)
	if err != nil {
		t.Fatalf("borrow calculation failed: %v", err)
	}
	if result.Cost != "0.2" {
		t.Fatalf("unexpected one-day borrow cost: %s", result.Cost)
	}
}

func TestCalculateBorrowCarryRejectsLongAndLookahead(t *testing.T) {
	input := BorrowCarryInput{
		InstrumentID: "BTCUSDT", PositionSide: OutcomeSideLong,
		Quantity: "1", MarkPrice: "100", AnnualizedRate: "0.1",
		StartAt: carryTestTime(0), EndAt: carryTestTime(1),
		RateAvailableAt: carryTestTime(0), SourceID: "provider-borrow",
	}
	if _, err := CalculateBorrowCarry(DefaultCarryCostPolicy(), input); err == nil ||
		!strings.Contains(err.Error(), "only for short") {
		t.Fatalf("expected long borrow rejection, got %v", err)
	}
	input.PositionSide = OutcomeSideShort
	input.RateAvailableAt = carryTestTime(1)
	if _, err := CalculateBorrowCarry(DefaultCarryCostPolicy(), input); err == nil ||
		!strings.Contains(err.Error(), "before it was available") {
		t.Fatalf("expected borrow lookahead rejection, got %v", err)
	}
}

func TestCalculateBorrowCarryRejectsInvalidIntervalsAndRates(t *testing.T) {
	input := BorrowCarryInput{
		InstrumentID: "BTCUSDT", PositionSide: OutcomeSideShort,
		Quantity: "1", MarkPrice: "100", AnnualizedRate: "-0.1",
		StartAt: carryTestTime(1), EndAt: carryTestTime(1),
		RateAvailableAt: carryTestTime(0), SourceID: "provider-borrow",
	}
	if _, err := CalculateBorrowCarry(DefaultCarryCostPolicy(), input); err == nil {
		t.Fatal("expected negative rate/invalid interval to be rejected")
	}
	input.AnnualizedRate = "0.1"
	if _, err := CalculateBorrowCarry(DefaultCarryCostPolicy(), input); err == nil ||
		!strings.Contains(err.Error(), "must follow start") {
		t.Fatalf("expected zero-duration interval rejection, got %v", err)
	}
}
