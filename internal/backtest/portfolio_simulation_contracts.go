package backtest

import (
	"errors"
	"fmt"
	"math/big"
	"sort"
	"strings"
	"time"
)

// PortfolioSignal is a confirmed, executable pattern signal. ConfirmedAt is
// the information-availability timestamp; execution may only occur at the
// matching next-candle open.
type PortfolioSignal struct {
	CandidateID       string             `json:"candidate_id"`
	InstrumentID      string             `json:"instrument_id"`
	Timeframe         string             `json:"timeframe"`
	Side              PatternOutcomeSide `json:"side"`
	ConfirmedAt       time.Time          `json:"confirmed_at"`
	StructuralStop    string             `json:"structural_stop"`
	FeatureRangeStart time.Time          `json:"feature_range_start,omitempty"`
	FeatureRangeEnd   time.Time          `json:"feature_range_end,omitempty"`
	AvailableAt       time.Time          `json:"available_at,omitempty"`
}

func (s PortfolioSignal) Validate() error {
	if strings.TrimSpace(s.CandidateID) == "" || strings.TrimSpace(s.InstrumentID) == "" {
		return errors.New("signal candidate and instrument IDs are required")
	}
	if !timeframePattern.MatchString(s.Timeframe) {
		return errors.New("signal timeframe must use a positive integer followed by m, h, d, or w")
	}
	if s.Side != OutcomeSideLong && s.Side != OutcomeSideShort {
		return errors.New("signal side must be long or short")
	}
	if err := validateUTCTimestamp(s.ConfirmedAt); err != nil {
		return fmt.Errorf("signal confirmed_at: %w", err)
	}
	if err := validatePositiveDecimal("signal structural stop", s.StructuralStop); err != nil {
		return err
	}
	if !s.FeatureRangeStart.IsZero() || !s.FeatureRangeEnd.IsZero() || !s.AvailableAt.IsZero() {
		if err := validateUTCTimestamp(s.FeatureRangeStart); err != nil {
			return fmt.Errorf("signal feature range start: %w", err)
		}
		if err := validateUTCTimestamp(s.FeatureRangeEnd); err != nil {
			return fmt.Errorf("signal feature range end: %w", err)
		}
		if err := validateUTCTimestamp(s.AvailableAt); err != nil {
			return fmt.Errorf("signal availability: %w", err)
		}
		if !s.FeatureRangeStart.Before(s.FeatureRangeEnd) || !s.FeatureRangeEnd.Equal(s.AvailableAt) {
			return errors.New("signal feature interval must be non-empty and end at its availability timestamp")
		}
		if !s.ConfirmedAt.After(s.AvailableAt) {
			return errors.New("signal execution timestamp must follow feature availability")
		}
		interval, err := timeframeDuration(s.Timeframe)
		if err != nil {
			return err
		}
		if s.ConfirmedAt.Sub(s.AvailableAt) > interval {
			return errors.New("signal execution timestamp exceeds one timeframe after feature availability")
		}
	}
	return nil
}

// PortfolioCandle contains exact decimal OHLC values. The engine must not
// convert these values through binary floating point for accounting.
type PortfolioCandle struct {
	InstrumentID  string    `json:"instrument_id"`
	Timeframe     string    `json:"timeframe"`
	OpenTime      time.Time `json:"open_time"`
	Open          string    `json:"open"`
	High          string    `json:"high"`
	Low           string    `json:"low"`
	Close         string    `json:"close"`
	IsFinal       bool      `json:"is_final"`
	QualityStatus string    `json:"quality_status"`
}

func (c PortfolioCandle) Validate() error {
	if strings.TrimSpace(c.InstrumentID) == "" {
		return errors.New("candle instrument ID is required")
	}
	if !timeframePattern.MatchString(c.Timeframe) {
		return errors.New("candle timeframe must use a positive integer followed by m, h, d, or w")
	}
	if err := validateUTCTimestamp(c.OpenTime); err != nil {
		return fmt.Errorf("candle open_time: %w", err)
	}
	if !c.IsFinal {
		return errors.New("portfolio candle must be finalized")
	}
	if c.QualityStatus != "valid" {
		return errors.New("portfolio candle quality status must be valid")
	}
	values := make([]*big.Rat, 4)
	for i, item := range []struct {
		name  string
		value string
	}{{"open", c.Open}, {"high", c.High}, {"low", c.Low}, {"close", c.Close}} {
		if err := validatePositiveDecimal("candle "+item.name, item.value); err != nil {
			return err
		}
		values[i], _ = decimalRat(item.value)
	}
	open, high, low, close := values[0], values[1], values[2], values[3]
	if high.Cmp(low) < 0 || high.Cmp(open) < 0 || high.Cmp(close) < 0 ||
		low.Cmp(open) > 0 || low.Cmp(close) > 0 {
		return errors.New("portfolio candle OHLC range is inconsistent")
	}
	return nil
}

type PortfolioSimulationRequest struct {
	RunID              string                    `json:"run_id"`
	DatasetFingerprint string                    `json:"dataset_fingerprint"`
	Range              EvaluationRange           `json:"range"`
	Scopes             []InstrumentScope         `json:"scopes"`
	Config             PortfolioConfig           `json:"config"`
	Execution          ExecutionPolicy           `json:"execution"`
	TradingCosts       TradingCostPolicy         `json:"trading_costs"`
	CarryCosts         CarryCostPolicy           `json:"carry_costs"`
	FundingEvents      []PortfolioFundingEvent   `json:"funding_events"`
	BorrowIntervals    []PortfolioBorrowInterval `json:"borrow_intervals"`
	Signals            []PortfolioSignal         `json:"signals"`
	Candles            []PortfolioCandle         `json:"candles"`
}

func (r PortfolioSimulationRequest) Validate() error {
	if strings.TrimSpace(r.RunID) == "" {
		return errors.New("portfolio simulation run ID is required")
	}
	if err := validateSHA256Fingerprint(r.DatasetFingerprint); err != nil {
		return fmt.Errorf("dataset fingerprint: %w", err)
	}
	if err := r.Range.Validate(); err != nil {
		return fmt.Errorf("evaluation range: %w", err)
	}
	if err := r.Config.Validate(); err != nil {
		return fmt.Errorf("portfolio config: %w", err)
	}
	if err := r.Execution.Validate(); err != nil {
		return fmt.Errorf("execution policy: %w", err)
	}
	if err := r.TradingCosts.Validate(); err != nil {
		return fmt.Errorf("trading cost policy: %w", err)
	}
	if err := r.CarryCosts.Validate(); err != nil {
		return fmt.Errorf("carry cost policy: %w", err)
	}
	if len(r.Scopes) == 0 || len(r.Candles) == 0 {
		return errors.New("at least one instrument scope and candle are required")
	}

	scopeKeys := make(map[string]struct{}, len(r.Scopes))
	for _, scope := range r.Scopes {
		if err := scope.Validate(); err != nil {
			return fmt.Errorf("instrument scope: %w", err)
		}
		key := portfolioSeriesKey(scope.InstrumentID, scope.Timeframe)
		if _, exists := scopeKeys[key]; exists {
			return errors.New("duplicate portfolio instrument/timeframe scope")
		}
		scopeKeys[key] = struct{}{}
	}

	candleKeys := make(map[string]time.Time)
	candleLookup := make(map[string]struct{}, len(r.Candles))
	for i, candle := range r.Candles {
		if err := candle.Validate(); err != nil {
			return fmt.Errorf("candle %d: %w", i, err)
		}
		key := portfolioSeriesKey(candle.InstrumentID, candle.Timeframe)
		if _, ok := scopeKeys[key]; !ok {
			return fmt.Errorf("candle %d does not match a declared instrument scope", i)
		}
		if candle.OpenTime.Before(r.Range.Start) || !candle.OpenTime.Before(r.Range.End) {
			return fmt.Errorf("candle %d is outside the evaluation range", i)
		}
		if previous, exists := candleKeys[key]; exists && !candle.OpenTime.After(previous) {
			return fmt.Errorf("candle %d is not strictly chronological within its series", i)
		}
		candleKeys[key] = candle.OpenTime
		candleLookup[portfolioCandleKey(key, candle.OpenTime)] = struct{}{}
	}

	candidateIDs := make(map[string]struct{}, len(r.Signals))
	for i, signal := range r.Signals {
		if err := signal.Validate(); err != nil {
			return fmt.Errorf("signal %d: %w", i, err)
		}
		key := portfolioSeriesKey(signal.InstrumentID, signal.Timeframe)
		if _, ok := scopeKeys[key]; !ok {
			return fmt.Errorf("signal %d does not match a declared instrument scope", i)
		}
		if signal.ConfirmedAt.Before(r.Range.Start) || !signal.ConfirmedAt.Before(r.Range.End) {
			return fmt.Errorf("signal %d is outside the evaluation range", i)
		}
		if _, exists := candidateIDs[signal.CandidateID]; exists {
			return errors.New("duplicate portfolio signal candidate ID")
		}
		candidateIDs[signal.CandidateID] = struct{}{}
		if _, exists := candleLookup[portfolioCandleKey(key, signal.ConfirmedAt)]; !exists {
			return fmt.Errorf("signal %d has no candle at its next-open execution timestamp", i)
		}
	}
	carryIDs := make(map[string]struct{}, len(r.FundingEvents)+len(r.BorrowIntervals))
	for i, event := range r.FundingEvents {
		if err := event.Validate(r.CarryCosts); err != nil {
			return fmt.Errorf("funding event %d: %w", i, err)
		}
		key := portfolioSeriesKey(event.Input.InstrumentID, event.Timeframe)
		if _, ok := scopeKeys[key]; !ok {
			return fmt.Errorf("funding event %d does not match a declared instrument scope", i)
		}
		if event.Input.FundingAt.Before(r.Range.Start) || !event.Input.FundingAt.Before(r.Range.End) {
			return fmt.Errorf("funding event %d is outside the evaluation range", i)
		}
		if _, exists := candleLookup[portfolioCandleKey(key, event.Input.FundingAt)]; !exists {
			return fmt.Errorf("funding event %d has no matching candle event timestamp", i)
		}
		if _, exists := carryIDs[event.ID]; exists {
			return errors.New("duplicate portfolio carry event ID")
		}
		carryIDs[event.ID] = struct{}{}
	}
	for i, interval := range r.BorrowIntervals {
		if err := interval.Validate(r.CarryCosts); err != nil {
			return fmt.Errorf("borrow interval %d: %w", i, err)
		}
		key := portfolioSeriesKey(interval.Input.InstrumentID, interval.Timeframe)
		if _, ok := scopeKeys[key]; !ok {
			return fmt.Errorf("borrow interval %d does not match a declared instrument scope", i)
		}
		if interval.Input.StartAt.Before(r.Range.Start) || !interval.Input.EndAt.Before(r.Range.End) {
			return fmt.Errorf("borrow interval %d is outside the evaluation range", i)
		}
		if _, exists := candleLookup[portfolioCandleKey(key, interval.Input.EndAt)]; !exists {
			return fmt.Errorf("borrow interval %d has no matching end event timestamp", i)
		}
		if _, exists := carryIDs[interval.ID]; exists {
			return errors.New("duplicate portfolio carry event ID")
		}
		carryIDs[interval.ID] = struct{}{}
	}
	return nil
}

func portfolioSeriesKey(instrumentID, timeframe string) string {
	return instrumentID + "\x00" + timeframe
}

func portfolioCandleKey(series string, openTime time.Time) string {
	return series + "\x00" + openTime.UTC().Format(time.RFC3339Nano)
}

// PortfolioEquityPoint is a timestamped account snapshot. Cash and equity are
// exact decimal strings in the configured quote currency.
type PortfolioEquityPoint struct {
	At            time.Time `json:"at"`
	Cash          string    `json:"cash"`
	Equity        string    `json:"equity"`
	OpenPositions int       `json:"open_positions"`
}

func (p PortfolioEquityPoint) Validate() error {
	if err := validateUTCTimestamp(p.At); err != nil {
		return fmt.Errorf("equity timestamp: %w", err)
	}
	if err := validatePositiveOrZeroDecimal("portfolio cash", p.Cash); err != nil {
		return err
	}
	if err := validatePositiveOrZeroDecimal("portfolio equity", p.Equity); err != nil {
		return err
	}
	if p.OpenPositions < 0 {
		return errors.New("open position count cannot be negative")
	}
	return nil
}

func validatePositiveOrZeroDecimal(name, value string) error {
	if !unsignedDecimalPattern.MatchString(value) {
		return fmt.Errorf("%s must be a canonical non-negative decimal string", name)
	}
	number, _ := decimalRat(value)
	if number.Sign() < 0 {
		return fmt.Errorf("%s cannot be negative", name)
	}
	return nil
}

type PortfolioOrderRejection struct {
	CandidateID string    `json:"candidate_id"`
	At          time.Time `json:"at"`
	Reason      string    `json:"reason"`
}

func (r PortfolioOrderRejection) Validate() error {
	if strings.TrimSpace(r.CandidateID) == "" || strings.TrimSpace(r.Reason) == "" {
		return errors.New("rejected order candidate ID and reason are required")
	}
	return validateUTCTimestamp(r.At)
}

type PortfolioSimulationResult struct {
	RunID              string                    `json:"run_id"`
	DatasetFingerprint string                    `json:"dataset_fingerprint,omitempty"`
	TradingCosts       TradingCostPolicy         `json:"trading_costs"`
	CarryCosts         CarryCostPolicy           `json:"carry_costs"`
	CarryRecords       []PortfolioCarryRecord    `json:"carry_records"`
	Trades             []TradeRecord             `json:"trades"`
	Equity             []PortfolioEquityPoint    `json:"equity"`
	Rejections         []PortfolioOrderRejection `json:"rejections"`
}

func (r PortfolioSimulationResult) Validate() error {
	if strings.TrimSpace(r.RunID) == "" {
		return errors.New("portfolio simulation result run ID is required")
	}
	if r.DatasetFingerprint != "" {
		if err := validateSHA256Fingerprint(r.DatasetFingerprint); err != nil {
			return fmt.Errorf("portfolio simulation result dataset fingerprint: %w", err)
		}
	}
	if err := r.TradingCosts.Validate(); err != nil {
		return fmt.Errorf("result trading cost policy: %w", err)
	}
	if err := r.CarryCosts.Validate(); err != nil {
		return fmt.Errorf("result carry cost policy: %w", err)
	}
	for i, record := range r.CarryRecords {
		if err := record.Validate(r.CarryCosts); err != nil {
			return fmt.Errorf("carry record %d: %w", i, err)
		}
	}
	tradesByID := make(map[string]TradeRecord, len(r.Trades))
	for i, trade := range r.Trades {
		if err := trade.Validate(); err != nil {
			return fmt.Errorf("trade %d: %w", i, err)
		}
		if trade.RunID != r.RunID {
			return fmt.Errorf("trade %d run ID does not match result", i)
		}
		if _, exists := tradesByID[trade.TradeID]; exists {
			return fmt.Errorf("duplicate trade ID %q in result", trade.TradeID)
		}
		tradesByID[trade.TradeID] = trade
	}
	carryTotals := make(map[string]*big.Rat)
	carryIDs := make(map[string]struct{}, len(r.CarryRecords))
	for i, record := range r.CarryRecords {
		if err := record.Validate(r.CarryCosts); err != nil {
			return fmt.Errorf("carry record %d: %w", i, err)
		}
		if _, exists := carryIDs[record.ID]; exists {
			return fmt.Errorf("duplicate carry record ID %q", record.ID)
		}
		carryIDs[record.ID] = struct{}{}
		if _, exists := tradesByID[record.TradeID]; !exists {
			return fmt.Errorf("carry record %d references unknown trade %q", i, record.TradeID)
		}
		if !record.At.After(tradesByID[record.TradeID].EntryAt) || record.At.After(tradesByID[record.TradeID].ExitAt) {
			return fmt.Errorf("carry record %d falls outside its trade lifetime", i)
		}
		if carryTotals[record.TradeID] == nil {
			carryTotals[record.TradeID] = new(big.Rat)
		}
		carryTotals[record.TradeID].Add(carryTotals[record.TradeID], mustRat(record.Cost))
	}
	for tradeID, trade := range tradesByID {
		total := carryTotals[tradeID]
		if total == nil {
			total = new(big.Rat)
		}
		if canonicalDecimalRat(total) != trade.TotalCarryCost {
			return fmt.Errorf("trade %q carry total does not reconcile with carry records", tradeID)
		}
	}
	var previous time.Time
	for i, point := range r.Equity {
		if err := point.Validate(); err != nil {
			return fmt.Errorf("equity point %d: %w", i, err)
		}
		if i > 0 && !point.At.After(previous) {
			return fmt.Errorf("equity point %d is not strictly chronological", i)
		}
		previous = point.At
	}
	for i, rejection := range r.Rejections {
		if err := rejection.Validate(); err != nil {
			return fmt.Errorf("rejection %d: %w", i, err)
		}
	}
	return nil
}

// SortPortfolioSignals returns a copy ordered by timestamp then candidate ID.
// It is used by the simulator to make simultaneous signal handling stable.
func SortPortfolioSignals(signals []PortfolioSignal) []PortfolioSignal {
	result := append([]PortfolioSignal(nil), signals...)
	sort.Slice(result, func(i, j int) bool {
		if result[i].ConfirmedAt.Equal(result[j].ConfirmedAt) {
			return result[i].CandidateID < result[j].CandidateID
		}
		return result[i].ConfirmedAt.Before(result[j].ConfirmedAt)
	})
	return result
}
