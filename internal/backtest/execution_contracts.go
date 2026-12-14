package backtest

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"strings"
	"time"
)

type ExecutionOrderSide string

const (
	OrderSideBuy  ExecutionOrderSide = "buy"
	OrderSideSell ExecutionOrderSide = "sell"
)

type ExecutionOrderPurpose string

const (
	OrderPurposeEntry ExecutionOrderPurpose = "entry"
	OrderPurposeExit  ExecutionOrderPurpose = "exit"
)

type ExecutionOrderIntent struct {
	ID           string                `json:"id"`
	RunID        string                `json:"run_id"`
	InstrumentID string                `json:"instrument_id"`
	Side         ExecutionOrderSide    `json:"side"`
	Purpose      ExecutionOrderPurpose `json:"purpose"`
	Quantity     string                `json:"quantity"`
	SubmittedAt  time.Time             `json:"submitted_at"`
	EligibleAt   time.Time             `json:"eligible_at"`
}

func (o ExecutionOrderIntent) Validate() error {
	if strings.TrimSpace(o.ID) == "" || strings.TrimSpace(o.RunID) == "" ||
		strings.TrimSpace(o.InstrumentID) == "" {
		return errors.New("order, run, and instrument IDs are required")
	}
	if o.Side != OrderSideBuy && o.Side != OrderSideSell {
		return errors.New("order side must be buy or sell")
	}
	if o.Purpose != OrderPurposeEntry && o.Purpose != OrderPurposeExit {
		return errors.New("order purpose must be entry or exit")
	}
	if err := validatePositiveDecimal("order quantity", o.Quantity); err != nil {
		return err
	}
	if err := validateUTCTimestamp(o.SubmittedAt); err != nil {
		return fmt.Errorf("order submitted_at: %w", err)
	}
	if err := validateUTCTimestamp(o.EligibleAt); err != nil {
		return fmt.Errorf("order eligible_at: %w", err)
	}
	if o.EligibleAt.Before(o.SubmittedAt) {
		return errors.New("order eligible_at must not precede submitted_at")
	}
	return nil
}

type ExecutionFill struct {
	OrderID               string    `json:"order_id"`
	InstrumentID          string    `json:"instrument_id"`
	Timeframe             string    `json:"timeframe"`
	Quantity              string    `json:"quantity"`
	Price                 string    `json:"price"`
	FilledAt              time.Time `json:"filled_at"`
	CandleOpenTime        time.Time `json:"candle_open_time"`
	DatasetFingerprint    string    `json:"dataset_fingerprint"`
	ExecutionModelID      string    `json:"execution_model_id"`
	ExecutionModelVersion int       `json:"execution_model_version"`
}

func (f ExecutionFill) Validate() error {
	if strings.TrimSpace(f.OrderID) == "" || strings.TrimSpace(f.InstrumentID) == "" {
		return errors.New("fill order and instrument IDs are required")
	}
	if !timeframePattern.MatchString(f.Timeframe) {
		return errors.New("fill timeframe must use a positive integer followed by m, h, d, or w")
	}
	if err := validatePositiveDecimal("fill quantity", f.Quantity); err != nil {
		return err
	}
	if err := validatePositiveDecimal("fill price", f.Price); err != nil {
		return err
	}
	if err := validateUTCTimestamp(f.FilledAt); err != nil {
		return fmt.Errorf("fill timestamp: %w", err)
	}
	if err := validateUTCTimestamp(f.CandleOpenTime); err != nil {
		return fmt.Errorf("fill candle timestamp: %w", err)
	}
	if !f.FilledAt.Equal(f.CandleOpenTime) {
		return errors.New("next-open fill timestamp must equal to candle open time")
	}
	if err := validateSHA256Fingerprint(f.DatasetFingerprint); err != nil {
		return fmt.Errorf("fill dataset fingerprint: %w", err)
	}
	if strings.TrimSpace(f.ExecutionModelID) == "" || f.ExecutionModelVersion <= 0 {
		return errors.New("execution model ID and positive version are required")
	}
	return nil
}

type ExecutionPolicy struct {
	ID                    string `json:"id"`
	Version               int    `json:"version"`
	EntryTiming           string `json:"entry_timing"`
	PartialFillPolicy     string `json:"partial_fill_policy"`
	IntrabarCollisionRule string `json:"intrabar_collision_rule"`
}

func DefaultExecutionPolicy() ExecutionPolicy {
	return ExecutionPolicy{
		ID: "ohlcv-next-open", Version: 1,
		EntryTiming:           "next_candle_open",
		PartialFillPolicy:     "all_or_none",
		IntrabarCollisionRule: "stop_first",
	}
}

func (p ExecutionPolicy) Validate() error {
	if strings.TrimSpace(p.ID) == "" || p.Version <= 0 {
		return errors.New("execution policy ID and positive version are required")
	}
	if p.EntryTiming != "next_candle_open" {
		return errors.New("unsupported execution entry timing")
	}
	if p.PartialFillPolicy != "all_or_none" {
		return errors.New("unsupported partial fill policy")
	}
	if p.IntrabarCollisionRule != "stop_first" {
		return errors.New("unsupported intrabar collision rule")
	}
	if p.ID == "ohlcv-next-open" && (p.Version != 1 ||
		p.EntryTiming != "next_candle_open" ||
		p.PartialFillPolicy != "all_or_none" ||
		p.IntrabarCollisionRule != "stop_first") {
		return errors.New("ohlcv-next-open-v1 parameters are immutable")
	}
	return nil
}

type PositionSizingPolicy struct {
	Method          string `json:"method"`
	RiskBudgetBPS   int    `json:"risk_budget_bps"`
	MaxNotionalBPS  int    `json:"max_notional_bps"`
	QuantityStep    string `json:"quantity_step"`
	MinimumQuantity string `json:"minimum_quantity"`
}

func (p PositionSizingPolicy) Validate() error {
	if p.Method != "fixed_risk" {
		return errors.New("unsupported position sizing method")
	}
	if p.RiskBudgetBPS < 1 || p.RiskBudgetBPS > 10000 {
		return errors.New("risk budget must be between 1 and 10000 basis points")
	}
	if p.MaxNotionalBPS < 1 || p.MaxNotionalBPS > 10000 {
		return errors.New("maximum notional must be between 1 and 10000 basis points")
	}
	if err := validatePositiveDecimal("quantity step", p.QuantityStep); err != nil {
		return err
	}
	if err := validatePositiveDecimal("minimum quantity", p.MinimumQuantity); err != nil {
		return err
	}
	return nil
}

type PortfolioConfig struct {
	QuoteCurrency    string               `json:"quote_currency"`
	InitialCash      string               `json:"initial_cash"`
	AllowShort       bool                 `json:"allow_short"`
	MaxOpenPositions int                  `json:"max_open_positions"`
	Sizing           PositionSizingPolicy `json:"sizing"`
}

func (p PortfolioConfig) Validate() error {
	if strings.TrimSpace(p.QuoteCurrency) == "" {
		return errors.New("portfolio quote currency is required")
	}
	if err := validatePositiveDecimal("initial cash", p.InitialCash); err != nil {
		return err
	}
	if p.MaxOpenPositions < 1 {
		return errors.New("maximum open positions must be positive")
	}
	if err := p.Sizing.Validate(); err != nil {
		return fmt.Errorf("position sizing: %w", err)
	}
	return nil
}

type PortfolioPosition struct {
	TradeID      string             `json:"trade_id"`
	InstrumentID string             `json:"instrument_id"`
	Side         PatternOutcomeSide `json:"side"`
	Quantity     string             `json:"quantity"`
	EntryPrice   string             `json:"entry_price"`
	StopPrice    string             `json:"stop_price"`
	TargetPrice  string             `json:"target_price"`
	OpenedAt     time.Time          `json:"opened_at"`
}

func (p PortfolioPosition) Validate() error {
	if strings.TrimSpace(p.TradeID) == "" || strings.TrimSpace(p.InstrumentID) == "" {
		return errors.New("position trade and instrument IDs are required")
	}
	if p.Side != OutcomeSideLong && p.Side != OutcomeSideShort {
		return errors.New("position side must be long or short")
	}
	for name, value := range map[string]string{
		"position quantity": p.Quantity, "entry price": p.EntryPrice,
		"stop price": p.StopPrice, "target price": p.TargetPrice,
	} {
		if err := validatePositiveDecimal(name, value); err != nil {
			return err
		}
	}
	entry, _ := decimalRat(p.EntryPrice)
	stop, _ := decimalRat(p.StopPrice)
	target, _ := decimalRat(p.TargetPrice)
	if p.Side == OutcomeSideLong && (stop.Cmp(entry) >= 0 || target.Cmp(entry) <= 0) {
		return errors.New("long position requires stop < entry < target")
	}
	if p.Side == OutcomeSideShort && (target.Cmp(entry) >= 0 || stop.Cmp(entry) <= 0) {
		return errors.New("short position requires target < entry < stop")
	}
	if err := validateUTCTimestamp(p.OpenedAt); err != nil {
		return fmt.Errorf("position opened_at: %w", err)
	}
	return nil
}

type TradeRecord struct {
	TradeID            string             `json:"trade_id"`
	CandidateID        string             `json:"candidate_id,omitempty"`
	RunID              string             `json:"run_id"`
	InstrumentID       string             `json:"instrument_id"`
	Timeframe          string             `json:"timeframe"`
	Side               PatternOutcomeSide `json:"side"`
	Quantity           string             `json:"quantity"`
	EntryPrice         string             `json:"entry_price"`
	ExitPrice          string             `json:"exit_price"`
	ExecutedEntryPrice string             `json:"executed_entry_price"`
	ExecutedExitPrice  string             `json:"executed_exit_price"`
	EntryFee           string             `json:"entry_fee"`
	ExitFee            string             `json:"exit_fee"`
	EntrySpreadCost    string             `json:"entry_spread_cost"`
	ExitSpreadCost     string             `json:"exit_spread_cost"`
	EntrySlippageCost  string             `json:"entry_slippage_cost"`
	ExitSlippageCost   string             `json:"exit_slippage_cost"`
	TotalTradingCost   string             `json:"total_trading_cost"`
	TotalCarryCost     string             `json:"total_carry_cost"`
	InitialRiskAmount  string             `json:"initial_risk_amount"`
	EntryAt            time.Time          `json:"entry_at"`
	ExitAt             time.Time          `json:"exit_at"`
	FeatureRangeStart  time.Time          `json:"feature_range_start,omitempty"`
	FeatureRangeEnd    time.Time          `json:"feature_range_end,omitempty"`
	AvailableAt        time.Time          `json:"available_at,omitempty"`
	ExitReason         string             `json:"exit_reason"`
	GrossPnL           string             `json:"gross_pnl"`
	NetPnL             string             `json:"net_pnl"`
}

func (t TradeRecord) Validate() error {
	if strings.TrimSpace(t.TradeID) == "" || strings.TrimSpace(t.RunID) == "" ||
		strings.TrimSpace(t.InstrumentID) == "" {
		return errors.New("trade, run, and instrument IDs are required")
	}
	if t.CandidateID != "" && strings.TrimSpace(t.CandidateID) == "" {
		return errors.New("trade candidate ID must not be blank when provided")
	}
	if !timeframePattern.MatchString(t.Timeframe) {
		return errors.New("trade timeframe must use a positive integer followed by m, h, d, or w")
	}
	if t.Side != OutcomeSideLong && t.Side != OutcomeSideShort {
		return errors.New("trade side must be long or short")
	}
	for name, value := range map[string]string{
		"trade quantity": t.Quantity, "entry price": t.EntryPrice, "exit price": t.ExitPrice,
		"executed entry price": t.ExecutedEntryPrice, "executed exit price": t.ExecutedExitPrice,
		"initial risk amount": t.InitialRiskAmount,
	} {
		if err := validatePositiveDecimal(name, value); err != nil {
			return err
		}
	}
	for name, value := range map[string]string{
		"entry fee": t.EntryFee, "exit fee": t.ExitFee,
		"entry spread cost": t.EntrySpreadCost, "exit spread cost": t.ExitSpreadCost,
		"entry slippage cost": t.EntrySlippageCost, "exit slippage cost": t.ExitSlippageCost,
		"total trading cost": t.TotalTradingCost,
	} {
		if err := validatePositiveOrZeroDecimal(name, value); err != nil {
			return err
		}
	}
	if err := validateCanonicalSignedDecimal("total carry cost", t.TotalCarryCost); err != nil {
		return err
	}
	if !signedDecimalPattern.MatchString(t.GrossPnL) || !signedDecimalPattern.MatchString(t.NetPnL) {
		return errors.New("gross and net PnL must be canonical decimal strings")
	}
	entryFee, _ := decimalRat(t.EntryFee)
	exitFee, _ := decimalRat(t.ExitFee)
	entrySpread, _ := decimalRat(t.EntrySpreadCost)
	exitSpread, _ := decimalRat(t.ExitSpreadCost)
	entrySlip, _ := decimalRat(t.EntrySlippageCost)
	exitSlip, _ := decimalRat(t.ExitSlippageCost)
	totalCost := new(big.Rat).Add(entryFee, exitFee)
	totalCost.Add(totalCost, entrySpread)
	totalCost.Add(totalCost, exitSpread)
	totalCost.Add(totalCost, entrySlip)
	totalCost.Add(totalCost, exitSlip)
	gross, _ := decimalRat(t.GrossPnL)
	carryCost, _ := decimalRat(t.TotalCarryCost)
	expectedNet := new(big.Rat).Sub(new(big.Rat).Sub(gross, totalCost), carryCost)
	if canonicalDecimalRat(totalCost) != t.TotalTradingCost || canonicalDecimalRat(expectedNet) != t.NetPnL {
		return errors.New("trade net PnL or total trading cost does not reconcile")
	}
	if err := validateUTCTimestamp(t.EntryAt); err != nil {
		return fmt.Errorf("trade entry_at: %w", err)
	}
	if err := validateUTCTimestamp(t.ExitAt); err != nil {
		return fmt.Errorf("trade exit_at: %w", err)
	}
	if !t.ExitAt.After(t.EntryAt) {
		return errors.New("trade exit_at must follow entry_at")
	}
	if !t.FeatureRangeStart.IsZero() || !t.FeatureRangeEnd.IsZero() || !t.AvailableAt.IsZero() {
		if strings.TrimSpace(t.CandidateID) == "" {
			return errors.New("trade candidate ID is required when feature provenance is present")
		}
		if err := validateUTCTimestamp(t.FeatureRangeStart); err != nil {
			return fmt.Errorf("trade feature range start: %w", err)
		}
		if err := validateUTCTimestamp(t.FeatureRangeEnd); err != nil {
			return fmt.Errorf("trade feature range end: %w", err)
		}
		if err := validateUTCTimestamp(t.AvailableAt); err != nil {
			return fmt.Errorf("trade feature availability: %w", err)
		}
		if !t.FeatureRangeStart.Before(t.FeatureRangeEnd) || !t.FeatureRangeEnd.Equal(t.AvailableAt) {
			return errors.New("trade feature interval must be non-empty and end at availability")
		}
		if !t.EntryAt.After(t.AvailableAt) {
			return errors.New("trade entry must follow feature availability")
		}
	}
	switch t.ExitReason {
	case "stop_loss", "take_profit", "signal", "end_of_test":
	default:
		return errors.New("unsupported trade exit reason")
	}
	return nil
}

var (
	unsignedDecimalPattern = regexp.MustCompile(`^(0|[1-9][0-9]*)(\.[0-9]+)?$`)
	signedDecimalPattern   = regexp.MustCompile(`^-?(0|[1-9][0-9]*)(\.[0-9]+)?$`)
)

func validateSHA256Fingerprint(value string) error {
	if len(value) != sha256.Size*2 {
		return errors.New("dataset fingerprint must be a 64-character SHA-256 hex digest")
	}
	if _, err := hex.DecodeString(value); err != nil {
		return errors.New("dataset fingerprint must be hexadecimal")
	}
	return nil
}

func validatePositiveDecimal(name, value string) error {
	if !unsignedDecimalPattern.MatchString(value) {
		return fmt.Errorf("%s must be a canonical non-negative decimal string", name)
	}
	number, _ := decimalRat(value)
	if number.Sign() <= 0 {
		return fmt.Errorf("%s must be positive", name)
	}
	return nil
}

func decimalRat(value string) (*big.Rat, bool) {
	number, ok := new(big.Rat).SetString(value)
	return number, ok
}
