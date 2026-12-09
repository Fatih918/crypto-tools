package backtest

import (
	"errors"
	"fmt"
	"math/big"
	"sort"
	"time"
)

const (
	PortfolioPerformancePolicyID      = "portfolio-performance-v1"
	PortfolioPerformancePolicyVersion = 1
)

type PerformancePolicy struct {
	ID      string `json:"id"`
	Version int    `json:"version"`
}

func DefaultPerformancePolicy() PerformancePolicy {
	return PerformancePolicy{ID: PortfolioPerformancePolicyID, Version: PortfolioPerformancePolicyVersion}
}

func (p PerformancePolicy) Validate() error {
	if p.ID != PortfolioPerformancePolicyID || p.Version != PortfolioPerformancePolicyVersion {
		return errors.New("unsupported portfolio performance policy")
	}
	return nil
}

type BenchmarkEquityPoint struct {
	At     time.Time `json:"at"`
	Equity string    `json:"equity"`
}

func (p BenchmarkEquityPoint) Validate() error {
	if err := validateUTCTimestamp(p.At); err != nil {
		return err
	}
	return validatePositiveDecimal("benchmark equity", p.Equity)
}

type PerformanceMetricsRequest struct {
	Policy          PerformancePolicy       `json:"policy"`
	InitialEquity   string                  `json:"initial_equity"`
	EvaluationStart time.Time               `json:"evaluation_start"`
	EvaluationEnd   time.Time               `json:"evaluation_end"`
	Simulation      PortfolioSimulationResult `json:"simulation"`
	Benchmark       []BenchmarkEquityPoint  `json:"benchmark,omitempty"`
}

type MetricAvailability string

const (
	MetricAvailable   MetricAvailability = "available"
	MetricUnavailable MetricAvailability = "unavailable"
	MetricUndefined   MetricAvailability = "undefined"
)

type PerformanceMetrics struct {
	Policy                    PerformancePolicy   `json:"policy"`
	TradeMetricsStatus        MetricAvailability  `json:"trade_metrics_status"`
	TradeCount                int                 `json:"trade_count"`
	WinCount                  int                 `json:"win_count"`
	LossCount                 int                 `json:"loss_count"`
	BreakevenCount            int                 `json:"breakeven_count"`
	WinRatePercent            string              `json:"win_rate_percent,omitempty"`
	LossRatePercent           string              `json:"loss_rate_percent,omitempty"`
	BreakevenRatePercent      string              `json:"breakeven_rate_percent,omitempty"`
	GrossProfit               string              `json:"gross_profit,omitempty"`
	GrossLoss                 string              `json:"gross_loss,omitempty"`
	NetProfit                 string              `json:"net_profit,omitempty"`
	NetLoss                   string              `json:"net_loss,omitempty"`
	ProfitFactorStatus        MetricAvailability  `json:"profit_factor_status"`
	ProfitFactor              string              `json:"profit_factor,omitempty"`
	NetExpectancyPerTrade     string              `json:"net_expectancy_per_trade,omitempty"`
	AverageWin                string              `json:"average_win,omitempty"`
	AverageLoss               string              `json:"average_loss,omitempty"`
	AverageRealizedR          string              `json:"average_realized_r,omitempty"`
	TotalReturnPercent        string              `json:"total_return_percent"`
	PeriodReturns             []PeriodReturn      `json:"period_returns"`
	MaxDrawdownAbsolute       string              `json:"max_drawdown_absolute"`
	MaxDrawdownPercent        string              `json:"max_drawdown_percent"`
	MaxDrawdownDurationSeconds int64              `json:"max_drawdown_duration_seconds"`
	TimeInMarketSeconds       int64               `json:"time_in_market_seconds"`
	ExposurePercent           string              `json:"exposure_percent"`
	BenchmarkStatus           MetricAvailability  `json:"benchmark_status"`
	BenchmarkReturnPercent    string              `json:"benchmark_return_percent,omitempty"`
	ExcessReturnPercent       string              `json:"excess_return_percent,omitempty"`
}

type PeriodReturn struct {
	At             time.Time `json:"at"`
	ReturnPercent  string    `json:"return_percent"`
}

type tradeInterval struct {
	start time.Time
	end   time.Time
}

// CalculatePerformanceMetrics derives descriptive metrics without mutating the
// simulation result. All monetary values and ratios use exact rational math.
func CalculatePerformanceMetrics(request PerformanceMetricsRequest) (PerformanceMetrics, error) {
	if err := request.Policy.Validate(); err != nil {
		return PerformanceMetrics{}, err
	}
	if err := validatePositiveDecimal("initial equity", request.InitialEquity); err != nil {
		return PerformanceMetrics{}, err
	}
	if err := validateUTCTimestamp(request.EvaluationStart); err != nil {
		return PerformanceMetrics{}, fmt.Errorf("evaluation start: %w", err)
	}
	if err := validateUTCTimestamp(request.EvaluationEnd); err != nil {
		return PerformanceMetrics{}, fmt.Errorf("evaluation end: %w", err)
	}
	if !request.EvaluationEnd.After(request.EvaluationStart) {
		return PerformanceMetrics{}, errors.New("evaluation end must follow evaluation start")
	}
	if err := request.Simulation.Validate(); err != nil {
		return PerformanceMetrics{}, fmt.Errorf("simulation result: %w", err)
	}
	if len(request.Simulation.Equity) == 0 {
		return PerformanceMetrics{}, errors.New("at least one equity observation is required")
	}

	initial := mustRat(request.InitialEquity)
	previousAt := request.EvaluationStart
	for i, point := range request.Simulation.Equity {
		if err := point.Validate(); err != nil {
			return PerformanceMetrics{}, fmt.Errorf("equity point %d: %w", i, err)
		}
		if point.At.Before(request.EvaluationStart) || point.At.After(request.EvaluationEnd) {
			return PerformanceMetrics{}, fmt.Errorf("equity point %d is outside evaluation window", i)
		}
		if !point.At.After(previousAt) && !(i == 0 && point.At.Equal(request.EvaluationStart)) {
			return PerformanceMetrics{}, fmt.Errorf("equity point %d is not after the prior baseline/observation", i)
		}
		if mustRat(point.Equity).Sign() <= 0 {
			return PerformanceMetrics{}, fmt.Errorf("equity point %d must be positive", i)
		}
		previousAt = point.At
	}

	metrics := PerformanceMetrics{
		Policy: request.Policy, TradeMetricsStatus: MetricUnavailable,
		TradeCount: len(request.Simulation.Trades), ProfitFactorStatus: MetricUnavailable,
		TotalReturnPercent: "0", PeriodReturns: []PeriodReturn{},
		MaxDrawdownAbsolute: "0", MaxDrawdownPercent: "0",
		TimeInMarketSeconds: 0, ExposurePercent: "0",
		BenchmarkStatus: MetricUnavailable,
	}
	finalEquity := mustRat(request.Simulation.Equity[len(request.Simulation.Equity)-1].Equity)
	metrics.TotalReturnPercent = percentage(new(big.Rat).Sub(new(big.Rat).Quo(finalEquity, initial), big.NewRat(1, 1)))
	base := new(big.Rat).Set(initial)
	for _, point := range request.Simulation.Equity {
		current := mustRat(point.Equity)
		metrics.PeriodReturns = append(metrics.PeriodReturns, PeriodReturn{
			At: point.At.UTC(), ReturnPercent: percentage(new(big.Rat).Sub(new(big.Rat).Quo(current, base), big.NewRat(1, 1))),
		})
		base = current
	}
	metrics.MaxDrawdownAbsolute, metrics.MaxDrawdownPercent, metrics.MaxDrawdownDurationSeconds =
		calculateDrawdown(initial, request.EvaluationStart, request.EvaluationEnd, request.Simulation.Equity)

	intervals := make([]tradeInterval, 0, len(request.Simulation.Trades))
	for i, trade := range request.Simulation.Trades {
		if err := trade.Validate(); err != nil {
			return PerformanceMetrics{}, fmt.Errorf("trade %d: %w", i, err)
		}
		start, end := trade.EntryAt, trade.ExitAt
		if start.Before(request.EvaluationStart) {
			start = request.EvaluationStart
		}
		if end.After(request.EvaluationEnd) {
			end = request.EvaluationEnd
		}
		if end.After(start) {
			intervals = append(intervals, tradeInterval{start: start, end: end})
		}
	}
	marketDuration := unionDuration(intervals)
	windowDuration := request.EvaluationEnd.Sub(request.EvaluationStart)
	metrics.TimeInMarketSeconds = int64(marketDuration / time.Second)
	metrics.ExposurePercent = percentage(new(big.Rat).Quo(
		new(big.Rat).SetInt64(int64(marketDuration)), new(big.Rat).SetInt64(int64(windowDuration)),
	))

	if len(request.Simulation.Trades) > 0 {
		if err := calculateTradeMetrics(&metrics, request.Simulation.Trades); err != nil {
			return PerformanceMetrics{}, err
		}
	}
	if len(request.Benchmark) > 0 {
		benchmarkReturn, err := calculateBenchmarkReturn(request.Benchmark, request.EvaluationStart, request.EvaluationEnd)
		if err != nil {
			return PerformanceMetrics{}, err
		}
		metrics.BenchmarkStatus = MetricAvailable
		metrics.BenchmarkReturnPercent = percentage(benchmarkReturn)
		metrics.ExcessReturnPercent = canonicalDecimalRat(new(big.Rat).Sub(mustRat(metrics.TotalReturnPercent), benchmarkReturn))
	}
	return metrics, nil
}

func calculateTradeMetrics(metrics *PerformanceMetrics, trades []TradeRecord) error {
	grossProfit, grossLoss := new(big.Rat), new(big.Rat)
	netProfit, netLoss := new(big.Rat), new(big.Rat)
	netTotal, realizedRTotal := new(big.Rat), new(big.Rat)
	winTotal, lossTotal := new(big.Rat), new(big.Rat)
	for _, trade := range trades {
		gross := mustRat(trade.GrossPnL)
		net := mustRat(trade.NetPnL)
		risk := mustRat(trade.InitialRiskAmount)
		netTotal.Add(netTotal, net)
		realizedRTotal.Add(realizedRTotal, new(big.Rat).Quo(net, risk))
		if gross.Sign() > 0 {
			grossProfit.Add(grossProfit, gross)
		} else if gross.Sign() < 0 {
			grossLoss.Sub(grossLoss, gross)
		}
		switch net.Sign() {
		case 1:
			metrics.WinCount++
			netProfit.Add(netProfit, net)
			winTotal.Add(winTotal, net)
		case -1:
			metrics.LossCount++
			netLoss.Sub(netLoss, net)
			lossTotal.Add(lossTotal, net)
		default:
			metrics.BreakevenCount++
		}
	}
	count := big.NewRat(int64(len(trades)), 1)
	metrics.TradeMetricsStatus = MetricAvailable
	metrics.WinRatePercent = percentage(new(big.Rat).Quo(big.NewRat(int64(metrics.WinCount), 1), count))
	metrics.LossRatePercent = percentage(new(big.Rat).Quo(big.NewRat(int64(metrics.LossCount), 1), count))
	metrics.BreakevenRatePercent = percentage(new(big.Rat).Quo(big.NewRat(int64(metrics.BreakevenCount), 1), count))
	metrics.GrossProfit, metrics.GrossLoss = canonicalDecimalRat(grossProfit), canonicalDecimalRat(grossLoss)
	metrics.NetProfit, metrics.NetLoss = canonicalDecimalRat(netProfit), canonicalDecimalRat(netLoss)
	metrics.NetExpectancyPerTrade = canonicalDecimalRat(new(big.Rat).Quo(netTotal, count))
	metrics.AverageRealizedR = canonicalDecimalRat(new(big.Rat).Quo(realizedRTotal, count))
	if metrics.WinCount > 0 {
		metrics.AverageWin = canonicalDecimalRat(new(big.Rat).Quo(winTotal, big.NewRat(int64(metrics.WinCount), 1)))
	}
	if metrics.LossCount > 0 {
		metrics.AverageLoss = canonicalDecimalRat(new(big.Rat).Quo(lossTotal, big.NewRat(int64(metrics.LossCount), 1)))
	}
	if netLoss.Sign() == 0 {
		metrics.ProfitFactorStatus = MetricUndefined
	} else {
		metrics.ProfitFactorStatus = MetricAvailable
		metrics.ProfitFactor = canonicalDecimalRat(new(big.Rat).Quo(netProfit, netLoss))
	}
	return nil
}

func calculateDrawdown(initial *big.Rat, start, end time.Time, points []PortfolioEquityPoint) (string, string, int64) {
	peak := new(big.Rat).Set(initial)
	peakAt := start
	maxAbsolute, maxPercent := new(big.Rat), new(big.Rat)
	var maxDuration time.Duration
	var maxPeakValue *big.Rat
	var maxPeakAt time.Time
	var maxTroughAt time.Time
	active := false

	for _, point := range points {
		equity := mustRat(point.Equity)
		if equity.Cmp(peak) >= 0 {
			if !maxTroughAt.IsZero() && maxPeakValue != nil &&
				equity.Cmp(maxPeakValue) >= 0 && maxDuration == end.Sub(maxPeakAt) {
				maxDuration = point.At.Sub(maxPeakAt)
			}
			peak.Set(equity)
			peakAt = point.At
			active = false
			continue
		}

		active = true
		absolute := new(big.Rat).Sub(peak, equity)
		pct := new(big.Rat).Quo(absolute, peak)
		if absolute.Cmp(maxAbsolute) > 0 {
			maxAbsolute.Set(absolute)
		}
		if pct.Cmp(maxPercent) > 0 {
			maxPercent.Set(pct)
			maxPeakValue = new(big.Rat).Set(peak)
			maxPeakAt = peakAt
			maxTroughAt = point.At
			maxDuration = end.Sub(peakAt)
		}
	}

	if active && !maxTroughAt.IsZero() && maxPeakValue != nil {
		maxDuration = end.Sub(maxPeakAt)
	}
	return canonicalDecimalRat(maxAbsolute), percentage(maxPercent), int64(maxDuration / time.Second)
}

func unionDuration(intervals []tradeInterval) time.Duration {
	if len(intervals) == 0 {
		return 0
	}
	sort.Slice(intervals, func(i, j int) bool {
		if intervals[i].start.Equal(intervals[j].start) {
			return intervals[i].end.Before(intervals[j].end)
		}
		return intervals[i].start.Before(intervals[j].start)
	})
	start, end := intervals[0].start, intervals[0].end
	total := time.Duration(0)
	for _, interval := range intervals[1:] {
		if !interval.start.After(end) {
			if interval.end.After(end) {
				end = interval.end
			}
			continue
		}
		total += end.Sub(start)
		start, end = interval.start, interval.end
	}
	return total + end.Sub(start)
}

func calculateBenchmarkReturn(points []BenchmarkEquityPoint, start, end time.Time) (*big.Rat, error) {
	var previous time.Time
	for i, point := range points {
		if err := point.Validate(); err != nil {
			return nil, fmt.Errorf("benchmark point %d: %w", i, err)
		}
		if i > 0 && !point.At.After(previous) {
			return nil, fmt.Errorf("benchmark point %d is not strictly chronological", i)
		}
		previous = point.At
	}
	if !points[0].At.Equal(start) || !points[len(points)-1].At.Equal(end) {
		return nil, errors.New("benchmark series must include exact evaluation start and end timestamps")
	}
	first, last := mustRat(points[0].Equity), mustRat(points[len(points)-1].Equity)
	return new(big.Rat).Sub(new(big.Rat).Quo(last, first), big.NewRat(1, 1)), nil
}

func percentage(value *big.Rat) string {
	return canonicalDecimalRat(new(big.Rat).Mul(value, big.NewRat(100, 1)))
}
