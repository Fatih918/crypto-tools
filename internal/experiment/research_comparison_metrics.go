package experiment

import (
	"errors"
	"fmt"
	"math/big"
	"sort"
	"strings"

	"github.com/Fatih918/crypto-tools/internal/backtest"
)

const ResearchComparisonMetricsPolicyVersion = 1

type ResearchComparisonMetricName string

const (
	ResearchMetricTradeCount         ResearchComparisonMetricName = "trade_count"
	ResearchMetricTotalReturnPercent ResearchComparisonMetricName = "total_return_percent"
	ResearchMetricNetExpectancy      ResearchComparisonMetricName = "net_expectancy_per_trade"
	ResearchMetricProfitFactor       ResearchComparisonMetricName = "profit_factor"
	ResearchMetricMaxDrawdownPercent ResearchComparisonMetricName = "max_drawdown_percent"
	ResearchMetricExposurePercent    ResearchComparisonMetricName = "exposure_percent"
	ResearchMetricBenchmarkReturn    ResearchComparisonMetricName = "benchmark_return_percent"
	ResearchMetricExcessReturn       ResearchComparisonMetricName = "excess_return_percent"
	ResearchMetricAverageRealizedR   ResearchComparisonMetricName = "average_realized_r"
)

type ResearchComparisonMetricsSource struct {
	Source  ResearchComparisonSource    `json:"source"`
	Metrics backtest.PerformanceMetrics `json:"metrics"`
}
type ResearchComparisonMetricObservation struct {
	SourceID string                      `json:"source_id"`
	Status   backtest.MetricAvailability `json:"status"`
	Value    string                      `json:"value"`
}
type ResearchComparisonMetricSummary struct {
	Name             ResearchComparisonMetricName `json:"name"`
	Status           backtest.MetricAvailability  `json:"status"`
	SampleCount      int                          `json:"sample_count"`
	AvailableCount   int                          `json:"available_count"`
	UnavailableCount int                          `json:"unavailable_count"`
	UndefinedCount   int                          `json:"undefined_count"`
	Mean             string                       `json:"mean"`
	Median           string                       `json:"median"`
	Minimum          string                       `json:"minimum"`
	Maximum          string                       `json:"maximum"`
}
type ResearchComparisonMetricSeries struct {
	Name         ResearchComparisonMetricName          `json:"name"`
	Observations []ResearchComparisonMetricObservation `json:"observations"`
	Summary      ResearchComparisonMetricSummary       `json:"summary"`
}
type ResearchComparisonMetricsReport struct {
	SchemaVersion     int                              `json:"schema_version"`
	PolicyVersion     int                              `json:"policy_version"`
	CohortFingerprint string                           `json:"cohort_fingerprint"`
	SourceCount       int                              `json:"source_count"`
	Series            []ResearchComparisonMetricSeries `json:"series"`
}

// BuildResearchComparisonMetrics summarizes immutable per-source metrics.
// The caller must integrity-verify source results and evidence before calling.
// Means/medians describe observations; they are not pooled returns or rankings.
func BuildResearchComparisonMetrics(identity ResearchComparisonIdentity, cohort ResearchComparisonCohort, sources []ResearchComparisonMetricsSource) (ResearchComparisonMetricsReport, error) {
	identityFingerprint, err := identity.Fingerprint()
	if err != nil {
		return ResearchComparisonMetricsReport{}, fmt.Errorf("comparison identity: %w", err)
	}
	if cohort.SchemaVersion != ResearchComparisonCohortSchemaVersion || cohort.IdentityFingerprint != identityFingerprint || !isResearchComparisonSHA256(cohort.Fingerprint) {
		return ResearchComparisonMetricsReport{}, errors.New("comparison cohort identity or schema is invalid")
	}
	rebuilt, err := BuildResearchComparisonCohort(identity, cohort.Sources)
	if err != nil || rebuilt.Fingerprint != cohort.Fingerprint {
		return ResearchComparisonMetricsReport{}, errors.New("comparison cohort fingerprint is invalid")
	}
	if len(sources) != len(cohort.Sources) {
		return ResearchComparisonMetricsReport{}, errors.New("comparison metric sources must exactly match cohort sources")
	}
	byID := make(map[string]ResearchComparisonMetricsSource, len(sources))
	for _, source := range sources {
		if source.Source.SourceID == "" {
			return ResearchComparisonMetricsReport{}, errors.New("comparison metric source ID is required")
		}
		if _, ok := byID[source.Source.SourceID]; ok {
			return ResearchComparisonMetricsReport{}, fmt.Errorf("duplicate comparison metric source %q", source.Source.SourceID)
		}
		byID[source.Source.SourceID] = source
	}
	ordered := make([]ResearchComparisonMetricsSource, 0, len(cohort.Sources))
	for _, expected := range cohort.Sources {
		source, ok := byID[expected.SourceID]
		if !ok || source.Source != expected {
			return ResearchComparisonMetricsReport{}, fmt.Errorf("comparison metric source %s does not match immutable cohort reference", expected.SourceID)
		}
		if source.Metrics.Policy != identity.MetricPolicy {
			return ResearchComparisonMetricsReport{}, fmt.Errorf("comparison metric source %s uses incompatible metric policy", expected.SourceID)
		}
		ordered = append(ordered, source)
	}
	names := []ResearchComparisonMetricName{ResearchMetricTradeCount, ResearchMetricTotalReturnPercent, ResearchMetricNetExpectancy, ResearchMetricProfitFactor, ResearchMetricMaxDrawdownPercent, ResearchMetricExposurePercent, ResearchMetricBenchmarkReturn, ResearchMetricExcessReturn, ResearchMetricAverageRealizedR}
	series := make([]ResearchComparisonMetricSeries, 0, len(names))
	for _, name := range names {
		observations := make([]ResearchComparisonMetricObservation, 0, len(ordered))
		for _, source := range ordered {
			observation, err := researchMetricObservation(name, source)
			if err != nil {
				return ResearchComparisonMetricsReport{}, fmt.Errorf("source %s metric %s: %w", source.Source.SourceID, name, err)
			}
			observations = append(observations, observation)
		}
		summary, err := summarizeResearchMetric(name, observations)
		if err != nil {
			return ResearchComparisonMetricsReport{}, err
		}
		series = append(series, ResearchComparisonMetricSeries{Name: name, Observations: observations, Summary: summary})
	}
	return ResearchComparisonMetricsReport{SchemaVersion: 1, PolicyVersion: ResearchComparisonMetricsPolicyVersion, CohortFingerprint: cohort.Fingerprint, SourceCount: len(ordered), Series: series}, nil
}

func researchMetricObservation(name ResearchComparisonMetricName, source ResearchComparisonMetricsSource) (ResearchComparisonMetricObservation, error) {
	m := source.Metrics
	if m.TradeCount < 0 {
		return ResearchComparisonMetricObservation{}, errors.New("trade count cannot be negative")
	}
	if m.TradeMetricsStatus == backtest.MetricAvailable && m.TradeCount == 0 {
		return ResearchComparisonMetricObservation{}, errors.New("available trade metrics require at least one trade")
	}
	if m.TradeMetricsStatus == backtest.MetricUnavailable && m.TradeCount != 0 {
		return ResearchComparisonMetricObservation{}, errors.New("unavailable trade metrics require zero trades")
	}
	if m.TradeMetricsStatus == backtest.MetricUnavailable && m.ProfitFactorStatus != backtest.MetricUnavailable {
		return ResearchComparisonMetricObservation{}, errors.New("profit factor cannot be defined without trade metrics")
	}
	if m.TradeCount < 0 {
		return ResearchComparisonMetricObservation{}, errors.New("trade count cannot be negative")
	}
	o := ResearchComparisonMetricObservation{SourceID: source.Source.SourceID}
	switch name {
	case ResearchMetricTradeCount:
		o.Status, o.Value = backtest.MetricAvailable, fmt.Sprintf("%d", m.TradeCount)
	case ResearchMetricTotalReturnPercent:
		o.Status, o.Value = backtest.MetricAvailable, m.TotalReturnPercent
	case ResearchMetricNetExpectancy:
		o.Status, o.Value = m.TradeMetricsStatus, m.NetExpectancyPerTrade
	case ResearchMetricProfitFactor:
		o.Status, o.Value = m.ProfitFactorStatus, m.ProfitFactor
	case ResearchMetricMaxDrawdownPercent:
		o.Status, o.Value = backtest.MetricAvailable, m.MaxDrawdownPercent
	case ResearchMetricExposurePercent:
		o.Status, o.Value = backtest.MetricAvailable, m.ExposurePercent
	case ResearchMetricBenchmarkReturn:
		o.Status, o.Value = m.BenchmarkStatus, m.BenchmarkReturnPercent
	case ResearchMetricExcessReturn:
		o.Status, o.Value = m.BenchmarkStatus, m.ExcessReturnPercent
	case ResearchMetricAverageRealizedR:
		o.Status, o.Value = m.TradeMetricsStatus, m.AverageRealizedR
	default:
		return o, fmt.Errorf("unsupported comparison metric %q", name)
	}
	if err := validateResearchMetricObservation(o); err != nil {
		return ResearchComparisonMetricObservation{}, err
	}
	return o, nil
}

func validateResearchMetricObservation(o ResearchComparisonMetricObservation) error {
	switch o.Status {
	case backtest.MetricAvailable:
		if strings.TrimSpace(o.Value) == "" {
			return errors.New("available metric must have a value")
		}
		if _, ok := new(big.Rat).SetString(o.Value); !ok {
			return errors.New("available metric must be a valid decimal")
		}
	case backtest.MetricUnavailable, backtest.MetricUndefined:
		if o.Value != "" {
			return errors.New("unavailable or undefined metric must not carry a numeric value")
		}
	default:
		return fmt.Errorf("unsupported metric availability %q", o.Status)
	}
	return nil
}

func summarizeResearchMetric(name ResearchComparisonMetricName, observations []ResearchComparisonMetricObservation) (ResearchComparisonMetricSummary, error) {
	s := ResearchComparisonMetricSummary{Name: name, SampleCount: len(observations)}
	values := make([]*big.Rat, 0, len(observations))
	for _, o := range observations {
		switch o.Status {
		case backtest.MetricAvailable:
			value, ok := new(big.Rat).SetString(o.Value)
			if !ok {
				return ResearchComparisonMetricSummary{}, fmt.Errorf("metric %s contains invalid decimal", name)
			}
			values = append(values, value)
			s.AvailableCount++
		case backtest.MetricUnavailable:
			s.UnavailableCount++
		case backtest.MetricUndefined:
			s.UndefinedCount++
		default:
			return ResearchComparisonMetricSummary{}, fmt.Errorf("metric %s contains unsupported availability %q", name, o.Status)
		}
	}
	if len(values) == 0 {
		if s.UnavailableCount > 0 {
			s.Status = backtest.MetricUnavailable
		} else {
			s.Status = backtest.MetricUndefined
		}
		return s, nil
	}
	s.Status = backtest.MetricAvailable
	sort.Slice(values, func(i, j int) bool { return values[i].Cmp(values[j]) < 0 })
	total := new(big.Rat)
	for _, value := range values {
		total.Add(total, value)
	}
	s.Mean = researchCanonicalDecimal(new(big.Rat).Quo(total, big.NewRat(int64(len(values)), 1)))
	middle := len(values) / 2
	if len(values)%2 == 1 {
		s.Median = researchCanonicalDecimal(values[middle])
	} else {
		s.Median = researchCanonicalDecimal(new(big.Rat).Quo(new(big.Rat).Add(values[middle-1], values[middle]), big.NewRat(2, 1)))
	}
	s.Minimum, s.Maximum = researchCanonicalDecimal(values[0]), researchCanonicalDecimal(values[len(values)-1])
	return s, nil
}

func researchCanonicalDecimal(value *big.Rat) string {
	formatted := value.FloatString(12)
	formatted = strings.TrimRight(strings.TrimRight(formatted, "0"), ".")
	if formatted == "" || formatted == "-0" {
		return "0"
	}
	return formatted
}
