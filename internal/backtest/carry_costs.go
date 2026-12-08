package backtest

import (
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"
)

const (
	CarryCostPolicyID      = "ohlcv-carry-cost"
	CarryCostPolicyVersion = 1

	FundingRateConventionPositiveLongPays = "positive_rate_long_pays"
	FundingNotionalBasisEventMarkPrice    = "event_mark_price"
	BorrowRateConventionAnnualized        = "annualized_decimal"
	BorrowDayCountACT365Fixed             = "act_365_fixed"
)

type CarryCostPolicy struct {
	ID                       string `json:"id"`
	Version                  int    `json:"version"`
	FundingRateConvention    string `json:"funding_rate_convention"`
	FundingNotionalBasis     string `json:"funding_notional_basis"`
	BorrowRateConvention     string `json:"borrow_rate_convention"`
	BorrowDayCountConvention string `json:"borrow_day_count_convention"`
}

func DefaultCarryCostPolicy() CarryCostPolicy {
	return CarryCostPolicy{
		ID: CarryCostPolicyID, Version: CarryCostPolicyVersion,
		FundingRateConvention:    FundingRateConventionPositiveLongPays,
		FundingNotionalBasis:     FundingNotionalBasisEventMarkPrice,
		BorrowRateConvention:     BorrowRateConventionAnnualized,
		BorrowDayCountConvention: BorrowDayCountACT365Fixed,
	}
}

func (p CarryCostPolicy) Validate() error {
	if strings.TrimSpace(p.ID) == "" || p.Version <= 0 {
		return errors.New("carry cost policy ID and positive version are required")
	}
	if p.FundingRateConvention != FundingRateConventionPositiveLongPays {
		return errors.New("unsupported funding rate sign convention")
	}
	if p.FundingNotionalBasis != FundingNotionalBasisEventMarkPrice {
		return errors.New("unsupported funding notional basis")
	}
	if p.BorrowRateConvention != BorrowRateConventionAnnualized {
		return errors.New("unsupported borrow rate convention")
	}
	if p.BorrowDayCountConvention != BorrowDayCountACT365Fixed {
		return errors.New("unsupported borrow day-count convention")
	}
	if p.ID == CarryCostPolicyID && (p.Version != CarryCostPolicyVersion ||
		p.FundingRateConvention != FundingRateConventionPositiveLongPays ||
		p.FundingNotionalBasis != FundingNotionalBasisEventMarkPrice ||
		p.BorrowRateConvention != BorrowRateConventionAnnualized ||
		p.BorrowDayCountConvention != BorrowDayCountACT365Fixed) {
		return errors.New("ohlcv-carry-cost-v1 parameters are immutable")
	}
	return nil
}

type FundingCarryInput struct {
	InstrumentID    string             `json:"instrument_id"`
	PositionSide    PatternOutcomeSide `json:"position_side"`
	Quantity        string             `json:"quantity"`
	MarkPrice       string             `json:"mark_price"`
	FundingRate     string             `json:"funding_rate"`
	FundingAt       time.Time          `json:"funding_at"`
	RateAvailableAt time.Time          `json:"rate_available_at"`
	SourceID        string             `json:"source_id"`
}

type FundingCarryResult struct {
	InstrumentID string             `json:"instrument_id"`
	PositionSide PatternOutcomeSide `json:"position_side"`
	Quantity     string             `json:"quantity"`
	MarkPrice    string             `json:"mark_price"`
	FundingRate  string             `json:"funding_rate"`
	FundingAt    time.Time          `json:"funding_at"`
	SourceID     string             `json:"source_id"`
	Cost         string             `json:"cost"`
}

// CalculateFundingCarry returns a signed quote-currency cash flow. A positive
// value is a debit; a negative value is a credit. Positive funding rates charge
// longs and credit shorts. The rate must have been available by the event time.
func CalculateFundingCarry(policy CarryCostPolicy, input FundingCarryInput) (FundingCarryResult, error) {
	if err := policy.Validate(); err != nil {
		return FundingCarryResult{}, fmt.Errorf("carry cost policy: %w", err)
	}
	if strings.TrimSpace(input.InstrumentID) == "" || strings.TrimSpace(input.SourceID) == "" {
		return FundingCarryResult{}, errors.New("funding instrument and source IDs are required")
	}
	if input.PositionSide != OutcomeSideLong && input.PositionSide != OutcomeSideShort {
		return FundingCarryResult{}, errors.New("funding position side must be long or short")
	}
	if err := validatePositiveDecimal("funding quantity", input.Quantity); err != nil {
		return FundingCarryResult{}, err
	}
	if err := validatePositiveDecimal("funding mark price", input.MarkPrice); err != nil {
		return FundingCarryResult{}, err
	}
	if err := validateCanonicalSignedDecimal("funding rate", input.FundingRate); err != nil {
		return FundingCarryResult{}, err
	}
	if err := validateUTCTimestamp(input.FundingAt); err != nil {
		return FundingCarryResult{}, fmt.Errorf("funding timestamp: %w", err)
	}
	if err := validateUTCTimestamp(input.RateAvailableAt); err != nil {
		return FundingCarryResult{}, fmt.Errorf("funding rate availability timestamp: %w", err)
	}
	if input.RateAvailableAt.After(input.FundingAt) {
		return FundingCarryResult{}, errors.New("funding rate cannot be used before it was available")
	}

	quantity, _ := decimalRat(input.Quantity)
	mark, _ := decimalRat(input.MarkPrice)
	rate, _ := decimalRat(input.FundingRate)
	cost := new(big.Rat).Mul(quantity, mark)
	cost.Mul(cost, rate)
	if input.PositionSide == OutcomeSideShort {
		cost.Neg(cost)
	}
	return FundingCarryResult{
		InstrumentID: input.InstrumentID, PositionSide: input.PositionSide,
		Quantity: canonicalDecimalRat(quantity), MarkPrice: canonicalDecimalRat(mark),
		FundingRate: canonicalDecimalRat(rate), FundingAt: input.FundingAt.UTC(),
		SourceID: input.SourceID, Cost: canonicalDecimalRat(cost),
	}, nil
}

type BorrowCarryInput struct {
	InstrumentID    string             `json:"instrument_id"`
	PositionSide    PatternOutcomeSide `json:"position_side"`
	Quantity        string             `json:"quantity"`
	MarkPrice       string             `json:"mark_price"`
	AnnualizedRate  string             `json:"annualized_rate"`
	StartAt         time.Time          `json:"start_at"`
	EndAt           time.Time          `json:"end_at"`
	RateAvailableAt time.Time          `json:"rate_available_at"`
	SourceID        string             `json:"source_id"`
}

type BorrowCarryResult struct {
	InstrumentID   string             `json:"instrument_id"`
	PositionSide   PatternOutcomeSide `json:"position_side"`
	Quantity       string             `json:"quantity"`
	MarkPrice      string             `json:"mark_price"`
	AnnualizedRate string             `json:"annualized_rate"`
	StartAt        time.Time          `json:"start_at"`
	EndAt          time.Time          `json:"end_at"`
	SourceID       string             `json:"source_id"`
	Cost           string             `json:"cost"`
}

// CalculateBorrowCarry accrues an explicitly supplied annualized borrow rate
// over an ACT/365 fixed interval. Borrow is modeled only for short positions;
// this does not imply that the portfolio simulator actually borrows an asset.
func CalculateBorrowCarry(policy CarryCostPolicy, input BorrowCarryInput) (BorrowCarryResult, error) {
	if err := policy.Validate(); err != nil {
		return BorrowCarryResult{}, fmt.Errorf("carry cost policy: %w", err)
	}
	if strings.TrimSpace(input.InstrumentID) == "" || strings.TrimSpace(input.SourceID) == "" {
		return BorrowCarryResult{}, errors.New("borrow instrument and source IDs are required")
	}
	if input.PositionSide != OutcomeSideShort {
		return BorrowCarryResult{}, errors.New("borrow carry is supported only for short positions")
	}
	if err := validatePositiveDecimal("borrow quantity", input.Quantity); err != nil {
		return BorrowCarryResult{}, err
	}
	if err := validatePositiveDecimal("borrow mark price", input.MarkPrice); err != nil {
		return BorrowCarryResult{}, err
	}
	if err := validateCanonicalNonNegativeDecimal("annualized borrow rate", input.AnnualizedRate); err != nil {
		return BorrowCarryResult{}, err
	}
	if err := validateUTCTimestamp(input.StartAt); err != nil {
		return BorrowCarryResult{}, fmt.Errorf("borrow interval start: %w", err)
	}
	if err := validateUTCTimestamp(input.EndAt); err != nil {
		return BorrowCarryResult{}, fmt.Errorf("borrow interval end: %w", err)
	}
	if err := validateUTCTimestamp(input.RateAvailableAt); err != nil {
		return BorrowCarryResult{}, fmt.Errorf("borrow rate availability timestamp: %w", err)
	}
	if !input.EndAt.After(input.StartAt) {
		return BorrowCarryResult{}, errors.New("borrow interval end must follow start")
	}
	if input.RateAvailableAt.After(input.StartAt) {
		return BorrowCarryResult{}, errors.New("borrow rate cannot be used before it was available")
	}

	quantity, _ := decimalRat(input.Quantity)
	mark, _ := decimalRat(input.MarkPrice)
	rate, _ := decimalRat(input.AnnualizedRate)
	notional := new(big.Rat).Mul(quantity, mark)
	durationNanos := input.EndAt.Sub(input.StartAt).Nanoseconds()
	yearNanos := int64((365 * 24 * time.Hour).Nanoseconds())
	accrualFraction := big.NewRat(durationNanos, yearNanos)
	cost := new(big.Rat).Mul(notional, rate)
	cost.Mul(cost, accrualFraction)
	return BorrowCarryResult{
		InstrumentID: input.InstrumentID, PositionSide: input.PositionSide,
		Quantity: canonicalDecimalRat(quantity), MarkPrice: canonicalDecimalRat(mark),
		AnnualizedRate: canonicalDecimalRat(rate), StartAt: input.StartAt.UTC(),
		EndAt: input.EndAt.UTC(), SourceID: input.SourceID,
		Cost: canonicalDecimalRat(cost),
	}, nil
}

func validateCanonicalSignedDecimal(name, value string) error {
	if !signedDecimalPattern.MatchString(value) {
		return fmt.Errorf("%s must be a canonical signed decimal string", name)
	}
	number, _ := decimalRat(value)
	if canonicalDecimalRat(number) != value {
		return fmt.Errorf("%s must use canonical decimal representation", name)
	}
	return nil
}

func validateCanonicalNonNegativeDecimal(name, value string) error {
	if err := validatePositiveOrZeroDecimal(name, value); err != nil {
		return err
	}
	number, _ := decimalRat(value)
	if canonicalDecimalRat(number) != value {
		return fmt.Errorf("%s must use canonical decimal representation", name)
	}
	return nil
}
