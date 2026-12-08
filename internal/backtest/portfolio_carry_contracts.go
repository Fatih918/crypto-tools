package backtest

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	PortfolioCarryFunding = "funding"
	PortfolioCarryBorrow  = "borrow"
)

// PortfolioFundingEvent is an explicitly sourced funding observation scheduled
// on the portfolio event timeline. The event applies only to a matching open
// position; it is never inferred from candle boundaries.
type PortfolioFundingEvent struct {
	ID        string            `json:"id"`
	Timeframe string            `json:"timeframe"`
	Input     FundingCarryInput `json:"input"`
}

func (e PortfolioFundingEvent) Validate(policy CarryCostPolicy) error {
	if strings.TrimSpace(e.ID) == "" {
		return errors.New("funding event ID is required")
	}
	if !timeframePattern.MatchString(e.Timeframe) {
		return errors.New("funding event timeframe is invalid")
	}
	if _, err := CalculateFundingCarry(policy, e.Input); err != nil {
		return err
	}
	return nil
}

// PortfolioBorrowInterval is an explicitly sourced accrual interval. The
// interval is booked at EndAt and must be fully contained in an open position.
type PortfolioBorrowInterval struct {
	ID        string           `json:"id"`
	Timeframe string           `json:"timeframe"`
	Input     BorrowCarryInput `json:"input"`
}

func (e PortfolioBorrowInterval) Validate(policy CarryCostPolicy) error {
	if strings.TrimSpace(e.ID) == "" {
		return errors.New("borrow interval ID is required")
	}
	if !timeframePattern.MatchString(e.Timeframe) {
		return errors.New("borrow interval timeframe is invalid")
	}
	if _, err := CalculateBorrowCarry(policy, e.Input); err != nil {
		return err
	}
	return nil
}

// PortfolioCarryRecord is the immutable, normalized ledger representation of
// a funding debit/credit or borrow accrual applied to a trade.
type PortfolioCarryRecord struct {
	ID           string    `json:"id"`
	Kind         string    `json:"kind"`
	TradeID      string    `json:"trade_id"`
	InstrumentID string    `json:"instrument_id"`
	At           time.Time `json:"at"`
	SourceID     string    `json:"source_id"`
	Cost         string    `json:"cost"`
}

func (r PortfolioCarryRecord) Validate(policy CarryCostPolicy) error {
	if strings.TrimSpace(r.ID) == "" || strings.TrimSpace(r.TradeID) == "" ||
		strings.TrimSpace(r.InstrumentID) == "" || strings.TrimSpace(r.SourceID) == "" {
		return errors.New("carry record IDs and source are required")
	}
	if r.Kind != PortfolioCarryFunding && r.Kind != PortfolioCarryBorrow {
		return errors.New("carry record kind must be funding or borrow")
	}
	if err := validateUTCTimestamp(r.At); err != nil {
		return fmt.Errorf("carry record timestamp: %w", err)
	}
	if err := validateCanonicalSignedDecimal("carry record cost", r.Cost); err != nil {
		return err
	}
	cost, _ := decimalRat(r.Cost)
	if r.Kind == PortfolioCarryBorrow && cost.Sign() < 0 {
		return errors.New("borrow carry record cannot be a credit")
	}
	if err := policy.Validate(); err != nil {
		return err
	}
	return nil
}
