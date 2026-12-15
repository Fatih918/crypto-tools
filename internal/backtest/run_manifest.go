package backtest

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"
)

const (
	BacktestRunManifestSchemaVersion = 1
	BacktestEngineVersionV1          = "cip-backtest-engine-v1"
)

var ErrUnsupportedBacktestEngineVersion = errors.New("unsupported backtest engine version")

func ValidateBacktestEngineVersion(version string) error {
	if version != BacktestEngineVersionV1 {
		return fmt.Errorf("%w: %q", ErrUnsupportedBacktestEngineVersion, version)
	}
	return nil
}

type BacktestRunStatus string

const (
	BacktestRunQueued    BacktestRunStatus = "queued"
	BacktestRunRunning   BacktestRunStatus = "running"
	BacktestRunSucceeded BacktestRunStatus = "succeeded"
	BacktestRunFailed    BacktestRunStatus = "failed"
	BacktestRunCancelled BacktestRunStatus = "cancelled"
)

// BacktestReproducibilityInput contains immutable computation inputs and
// algorithm versions. Runtime timestamps, status, warnings, and outputs are
// deliberately excluded from its fingerprint.
type BacktestReproducibilityInput struct {
	Strategy       StrategyConfiguration `json:"strategy"`
	Dataset        DatasetIdentity       `json:"dataset"`
	Scopes         []InstrumentScope     `json:"scopes"`
	Range          EvaluationRange       `json:"range"`
	UniversePolicy string                `json:"universe_policy"`
	Execution      ExecutionPolicy       `json:"execution"`
	Portfolio      PortfolioConfig       `json:"portfolio"`
	TradingCosts   TradingCostPolicy     `json:"trading_costs"`
	CarryCosts     CarryCostPolicy       `json:"carry_costs"`
	EngineVersion  string                `json:"engine_version"`
	Performance    PerformancePolicy     `json:"performance"`
}

func (i BacktestReproducibilityInput) Validate() error {
	if err := i.Strategy.Validate(); err != nil {
		return fmt.Errorf("strategy: %w", err)
	}
	if err := i.Dataset.Validate(); err != nil {
		return fmt.Errorf("dataset: %w", err)
	}
	if len(i.Scopes) == 0 {
		return errors.New("at least one instrument scope is required")
	}
	seen := make(map[string]struct{}, len(i.Scopes))
	for index, scope := range i.Scopes {
		if err := scope.Validate(); err != nil {
			return fmt.Errorf("scope %d: %w", index, err)
		}
		key := scope.InstrumentID + "\x00" + scope.VenueID + "\x00" + scope.MarketType + "\x00" + scope.Timeframe
		if _, exists := seen[key]; exists {
			return fmt.Errorf("duplicate instrument scope at index %d", index)
		}
		seen[key] = struct{}{}
	}
	if err := i.Range.Validate(); err != nil {
		return fmt.Errorf("evaluation range: %w", err)
	}
	if source := i.Dataset.SourceRange; source != nil {
		if i.Range.Start.Before(source.Start) || i.Range.End.After(source.End) {
			return errors.New("evaluation range must be contained in immutable dataset source range")
		}
	}
	if strings.TrimSpace(i.UniversePolicy) == "" {
		return errors.New("universe policy is required")
	}
	if err := i.Execution.Validate(); err != nil {
		return fmt.Errorf("execution policy: %w", err)
	}
	if err := i.Portfolio.Validate(); err != nil {
		return fmt.Errorf("portfolio configuration: %w", err)
	}
	if err := i.TradingCosts.Validate(); err != nil {
		return fmt.Errorf("trading cost policy: %w", err)
	}
	if err := i.CarryCosts.Validate(); err != nil {
		return fmt.Errorf("carry cost policy: %w", err)
	}
	if strings.TrimSpace(i.EngineVersion) == "" {
		return errors.New("backtest engine version is required")
	}
	if err := i.Performance.Validate(); err != nil {
		return fmt.Errorf("performance policy: %w", err)
	}
	return nil
}

// BacktestMissingData records an explicit missing-data interval. It does not
// claim that missing candles were repaired, interpolated, or safely skipped.
type BacktestMissingData struct {
	InstrumentID string    `json:"instrument_id"`
	Timeframe    string    `json:"timeframe"`
	Start        time.Time `json:"start"`
	End          time.Time `json:"end"`
	Reason       string    `json:"reason"`
}

func (m BacktestMissingData) Validate(scopes []InstrumentScope, evaluation EvaluationRange) error {
	if strings.TrimSpace(m.InstrumentID) == "" || !timeframePattern.MatchString(m.Timeframe) {
		return errors.New("missing-data instrument and valid timeframe are required")
	}
	if err := validateUTCTimestamp(m.Start); err != nil {
		return fmt.Errorf("missing-data start: %w", err)
	}
	if err := validateUTCTimestamp(m.End); err != nil {
		return fmt.Errorf("missing-data end: %w", err)
	}
	if !m.End.After(m.Start) {
		return errors.New("missing-data end must follow start")
	}
	if m.Start.Before(evaluation.Start) || m.End.After(evaluation.End) {
		return errors.New("missing-data interval must be within the evaluation range")
	}
	if strings.TrimSpace(m.Reason) == "" {
		return errors.New("missing-data reason is required")
	}
	for _, scope := range scopes {
		if scope.InstrumentID == m.InstrumentID && scope.Timeframe == m.Timeframe {
			return nil
		}
	}
	return errors.New("missing-data interval does not match a declared instrument/timeframe scope")
}

// BacktestRunManifest is the append-only provenance envelope for one run.
// Simulation rows and calculated metrics are persisted separately later.
type BacktestRunManifest struct {
	SchemaVersion    int                          `json:"schema_version"`
	RunID            string                       `json:"run_id"`
	Input            BacktestReproducibilityInput `json:"input"`
	InputFingerprint string                       `json:"input_fingerprint"`
	Status           BacktestRunStatus            `json:"status"`
	CreatedAt        time.Time                    `json:"created_at"`
	StartedAt        *time.Time                   `json:"started_at,omitempty"`
	FinishedAt       *time.Time                   `json:"finished_at,omitempty"`
	Warnings         []string                     `json:"warnings"`
	MissingData      []BacktestMissingData        `json:"missing_data"`
}

func (m BacktestRunManifest) Validate() error {
	if m.SchemaVersion != BacktestRunManifestSchemaVersion {
		return fmt.Errorf("unsupported backtest run manifest schema version %d", m.SchemaVersion)
	}
	if strings.TrimSpace(m.RunID) == "" {
		return errors.New("backtest run ID is required")
	}
	if err := m.Input.Validate(); err != nil {
		return fmt.Errorf("reproducibility input: %w", err)
	}
	fingerprint, err := FingerprintBacktestInput(m.Input)
	if err != nil {
		return fmt.Errorf("calculate input fingerprint: %w", err)
	}
	if m.InputFingerprint != fingerprint {
		return errors.New("backtest input fingerprint does not match immutable inputs")
	}
	if err := validateUTCTimestamp(m.CreatedAt); err != nil {
		return fmt.Errorf("created_at: %w", err)
	}
	switch m.Status {
	case BacktestRunQueued:
		if m.StartedAt != nil || m.FinishedAt != nil {
			return errors.New("queued run cannot have started_at or finished_at")
		}
	case BacktestRunRunning:
		if m.StartedAt == nil || m.FinishedAt != nil {
			return errors.New("running run requires started_at and forbids finished_at")
		}
	case BacktestRunSucceeded, BacktestRunFailed:
		if m.StartedAt == nil || m.FinishedAt == nil {
			return errors.New("succeeded or failed run requires started_at and finished_at")
		}
	case BacktestRunCancelled:
		if m.FinishedAt == nil {
			return errors.New("cancelled run requires finished_at")
		}
	default:
		return fmt.Errorf("unsupported backtest run status %q", m.Status)
	}
	if m.StartedAt != nil {
		if err := validateUTCTimestamp(*m.StartedAt); err != nil {
			return fmt.Errorf("started_at: %w", err)
		}
		if m.StartedAt.Before(m.CreatedAt) {
			return errors.New("started_at cannot precede created_at")
		}
	}
	if m.FinishedAt != nil {
		if err := validateUTCTimestamp(*m.FinishedAt); err != nil {
			return fmt.Errorf("finished_at: %w", err)
		}
		if m.FinishedAt.Before(m.CreatedAt) || (m.StartedAt != nil && m.FinishedAt.Before(*m.StartedAt)) {
			return errors.New("finished_at cannot precede creation or started_at")
		}
	}
	for index, warning := range m.Warnings {
		if strings.TrimSpace(warning) == "" {
			return fmt.Errorf("warning %d is empty", index)
		}
	}
	for index, missing := range m.MissingData {
		if err := missing.Validate(m.Input.Scopes, m.Input.Range); err != nil {
			return fmt.Errorf("missing-data record %d: %w", index, err)
		}
	}
	return nil
}

// FingerprintBacktestInput returns a SHA-256 fingerprint of normalized,
// immutable run inputs. It is stable across JSON object-key and scope order.
func FingerprintBacktestInput(input BacktestReproducibilityInput) (string, error) {
	if err := input.Validate(); err != nil {
		return "", err
	}
	canonical, err := canonicalBacktestInput(input)
	if err != nil {
		return "", err
	}
	payload, err := json.Marshal(canonical)
	if err != nil {
		return "", fmt.Errorf("marshal canonical backtest input: %w", err)
	}
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:]), nil
}

func canonicalBacktestInput(input BacktestReproducibilityInput) (BacktestReproducibilityInput, error) {
	canonical := input
	parameters, err := canonicalJSONObject(input.Strategy.Parameters)
	if err != nil {
		return BacktestReproducibilityInput{}, fmt.Errorf("canonicalize strategy parameters: %w", err)
	}
	canonical.Strategy.Parameters = parameters
	canonical.Scopes = append([]InstrumentScope(nil), input.Scopes...)
	sort.Slice(canonical.Scopes, func(i, j int) bool {
		left, right := canonical.Scopes[i], canonical.Scopes[j]
		if left.InstrumentID != right.InstrumentID {
			return left.InstrumentID < right.InstrumentID
		}
		if left.VenueID != right.VenueID {
			return left.VenueID < right.VenueID
		}
		if left.MarketType != right.MarketType {
			return left.MarketType < right.MarketType
		}
		return left.Timeframe < right.Timeframe
	})
	return canonical, nil
}

func canonicalJSONObject(raw json.RawMessage) (json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return nil, errors.New("strategy parameters contain multiple JSON values")
		}
		return nil, err
	}
	if _, ok := value.(map[string]any); !ok {
		return nil, errors.New("strategy parameters must be a JSON object")
	}
	canonical, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	return canonical, nil
}
