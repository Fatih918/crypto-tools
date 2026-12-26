package experiment

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
)

const (
	RollingWindowScheduleSchemaVersion = 1
	MaxRollingEvaluationWindows        = 1000
)

type WalkForwardMode string

const (
	WalkForwardRolling  WalkForwardMode = "rolling"
	WalkForwardAnchored WalkForwardMode = "anchored"
)

type WalkForwardIdentity struct {
	DatasetFingerprint       string `json:"dataset_fingerprint"`
	StrategyFingerprint      string `json:"strategy_fingerprint"`
	EngineVersion            string `json:"engine_version"`
	MetricVersion            string `json:"metric_version"`
	ExecutionCostFingerprint string `json:"execution_cost_fingerprint"`
}

type WalkForwardSpec struct {
	Mode           WalkForwardMode    `json:"mode"`
	WindowDuration time.Duration      `json:"window_duration"`
	StepDuration   time.Duration      `json:"step_duration"`
	Ratios         SplitRatios        `json:"ratios"`
	PurgeEmbargo   PurgeEmbargoPolicy `json:"purge_embargo"`
}

type SkippedWalkForwardWindow struct {
	Index  int                      `json:"index"`
	Range  backtest.EvaluationRange `json:"range"`
	Reason string                   `json:"reason"`
}

type WalkForwardWindow struct {
	Index            int                      `json:"index"`
	ID               string                   `json:"id"`
	Range            backtest.EvaluationRange `json:"range"`
	Split            ChronologicalSplit       `json:"split"`
	LeakageSafeSplit LeakageSafeSplit         `json:"leakage_safe_split"`
}

type WalkForwardSchedule struct {
	SchemaVersion int                        `json:"schema_version"`
	Identity      WalkForwardIdentity        `json:"identity"`
	SourceRange   backtest.EvaluationRange   `json:"source_range"`
	Scopes        []backtest.InstrumentScope `json:"scopes"`
	Spec          WalkForwardSpec            `json:"spec"`
	Windows       []WalkForwardWindow        `json:"windows"`
	Skipped       []SkippedWalkForwardWindow `json:"skipped_windows"`
	Fingerprint   string                     `json:"fingerprint"`
}

// BuildWalkForwardSchedule creates a deterministic sequence of independent
// train/validation/test evaluations. Rolling windows move both boundaries;
// anchored windows keep the start fixed and extend the end by StepDuration.
// Test ranges must be disjoint and strictly chronological so a test interval
// is never silently counted twice. Earlier completed windows may become
// historical input to later windows, but later data cannot affect earlier ones.
func BuildWalkForwardSchedule(
	identity WalkForwardIdentity,
	sourceRange backtest.EvaluationRange,
	scopes []backtest.InstrumentScope,
	spec WalkForwardSpec,
) (WalkForwardSchedule, error) {
	if err := validateWalkForwardIdentity(identity); err != nil {
		return WalkForwardSchedule{}, fmt.Errorf("%w: walk-forward identity: %v", ErrInvalidExperiment, err)
	}
	if err := sourceRange.Validate(); err != nil {
		return WalkForwardSchedule{}, fmt.Errorf("%w: source range: %v", ErrInvalidExperiment, err)
	}
	if len(scopes) == 0 {
		return WalkForwardSchedule{}, fmt.Errorf("%w: at least one scope is required", ErrInvalidExperiment)
	}
	if spec.Mode != WalkForwardRolling && spec.Mode != WalkForwardAnchored {
		return WalkForwardSchedule{}, fmt.Errorf("%w: unsupported walk-forward mode %q", ErrInvalidExperiment, spec.Mode)
	}
	if spec.WindowDuration <= 0 || spec.StepDuration <= 0 {
		return WalkForwardSchedule{}, fmt.Errorf("%w: window and step durations must be positive", ErrInvalidExperiment)
	}
	if err := spec.Ratios.Validate(); err != nil {
		return WalkForwardSchedule{}, fmt.Errorf("%w: split ratios: %v", ErrInvalidExperiment, err)
	}
	if err := spec.PurgeEmbargo.Validate(); err != nil {
		return WalkForwardSchedule{}, fmt.Errorf("%w: purge/embargo policy: %v", ErrInvalidExperiment, err)
	}

	normalizedScopes := append([]backtest.InstrumentScope(nil), scopes...)
	for i, scope := range normalizedScopes {
		if err := scope.Validate(); err != nil {
			return WalkForwardSchedule{}, fmt.Errorf("%w: scope %d: %v", ErrInvalidExperiment, i, err)
		}
	}
	sort.Slice(normalizedScopes, func(i, j int) bool {
		left, right := normalizedScopes[i], normalizedScopes[j]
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

	alignmentSeconds := int64(0)
	for i, scope := range normalizedScopes {
		seconds, err := timeframeSeconds(scope.Timeframe)
		if err != nil {
			return WalkForwardSchedule{}, fmt.Errorf("%w: scope %d timeframe: %v", ErrInvalidExperiment, i, err)
		}
		if alignmentSeconds == 0 {
			alignmentSeconds = seconds
		} else {
			alignmentSeconds, err = leastCommonMultiple(alignmentSeconds, seconds)
			if err != nil {
				return WalkForwardSchedule{}, fmt.Errorf("%w: common timeframe: %v", ErrInvalidExperiment, err)
			}
		}
	}
	if alignmentSeconds <= 0 || alignmentSeconds > math.MaxInt64/int64(time.Second) {
		return WalkForwardSchedule{}, fmt.Errorf("%w: common timeframe exceeds supported duration", ErrInvalidExperiment)
	}
	alignment := time.Duration(alignmentSeconds) * time.Second
	if spec.WindowDuration%alignment != 0 || spec.StepDuration%alignment != 0 ||
		spec.PurgeEmbargo.PurgeDuration%alignment != 0 ||
		spec.PurgeEmbargo.EmbargoDuration%alignment != 0 {
		return WalkForwardSchedule{}, fmt.Errorf("%w: window, step, purge, and embargo durations must align to the common timeframe", ErrInvalidExperiment)
	}

	source := backtest.EvaluationRange{Start: sourceRange.Start.UTC(), End: sourceRange.End.UTC()}
	if !source.Start.Before(source.End) {
		return WalkForwardSchedule{}, fmt.Errorf("%w: source range must have positive duration", ErrInvalidExperiment)
	}
	identity.DatasetFingerprint = strings.ToLower(identity.DatasetFingerprint)
	identity.StrategyFingerprint = strings.ToLower(identity.StrategyFingerprint)
	identity.ExecutionCostFingerprint = strings.ToLower(identity.ExecutionCostFingerprint)

	schedule := WalkForwardSchedule{
		SchemaVersion: RollingWindowScheduleSchemaVersion,
		Identity:      identity,
		SourceRange:   source,
		Scopes:        normalizedScopes,
		Spec:          spec,
		Windows:       make([]WalkForwardWindow, 0),
		Skipped:       make([]SkippedWalkForwardWindow, 0),
	}

	var previousTestEnd time.Time
	currentStart := source.Start
	currentAnchoredEnd := source.Start.Add(spec.WindowDuration)
scheduleLoop:
	for index := 0; ; index++ {
		if index == MaxRollingEvaluationWindows {
			switch spec.Mode {
			case WalkForwardRolling:
				if currentStart.Before(source.End) {
					if currentStart.Add(spec.WindowDuration).After(source.End) {
						schedule.Skipped = append(schedule.Skipped, SkippedWalkForwardWindow{
							Index: index, Range: backtest.EvaluationRange{Start: currentStart, End: source.End},
							Reason: "insufficient_history_for_full_window",
						})
						break scheduleLoop
					}
					return WalkForwardSchedule{}, fmt.Errorf("%w: walk-forward schedule exceeds %d windows", ErrExperimentTooLarge, MaxRollingEvaluationWindows)
				}
			case WalkForwardAnchored:
				if !currentAnchoredEnd.After(source.End) {
					return WalkForwardSchedule{}, fmt.Errorf("%w: walk-forward schedule exceeds %d windows", ErrExperimentTooLarge, MaxRollingEvaluationWindows)
				}
				schedule.Skipped = append(schedule.Skipped, SkippedWalkForwardWindow{
					Index: index, Range: source, Reason: "insufficient_history_for_next_anchored_step",
				})
			}
			break scheduleLoop
		}
		var windowRange backtest.EvaluationRange
		switch spec.Mode {
		case WalkForwardRolling:
			if !currentStart.Before(source.End) {
				break scheduleLoop
			}
			windowEnd := currentStart.Add(spec.WindowDuration)
			if windowEnd.After(source.End) {
				schedule.Skipped = append(schedule.Skipped, SkippedWalkForwardWindow{
					Index: index, Range: backtest.EvaluationRange{Start: currentStart, End: source.End},
					Reason: "insufficient_history_for_full_window",
				})
				break scheduleLoop
			}
			windowRange = backtest.EvaluationRange{Start: currentStart, End: windowEnd}
			currentStart = currentStart.Add(spec.StepDuration)
		case WalkForwardAnchored:
			if currentAnchoredEnd.After(source.End) {
				schedule.Skipped = append(schedule.Skipped, SkippedWalkForwardWindow{
					Index: index, Range: source,
					Reason: "insufficient_history_for_next_anchored_step",
				})
				break scheduleLoop
			}
			windowRange = backtest.EvaluationRange{Start: source.Start, End: currentAnchoredEnd}
			currentAnchoredEnd = currentAnchoredEnd.Add(spec.StepDuration)
		}

		split, err := BuildChronologicalSplit(identity.DatasetFingerprint, windowRange, normalizedScopes, spec.Ratios)
		if err != nil {
			return WalkForwardSchedule{}, fmt.Errorf("%w: build window %d split: %v", ErrInvalidExperiment, index, err)
		}
		leakageSafe, err := ApplyPurgeEmbargo(split, spec.PurgeEmbargo)
		if err != nil {
			return WalkForwardSchedule{}, fmt.Errorf("%w: build window %d leakage controls: %v", ErrInvalidExperiment, index, err)
		}
		testRange := split.Partitions[2].Range
		if !previousTestEnd.IsZero() && testRange.Start.Before(previousTestEnd) {
			return WalkForwardSchedule{}, fmt.Errorf("%w: test ranges overlap at window %d; increase step duration", ErrInvalidExperiment, index)
		}
		previousTestEnd = testRange.End

		window := WalkForwardWindow{Index: index, Range: windowRange, Split: split, LeakageSafeSplit: leakageSafe}
		window.ID, err = fingerprintWalkForwardWindow(identity, spec, window)
		if err != nil {
			return WalkForwardSchedule{}, fmt.Errorf("%w: fingerprint window %d: %v", ErrInvalidExperiment, index, err)
		}
		schedule.Windows = append(schedule.Windows, window)
	}
	if len(schedule.Windows) == 0 && len(schedule.Skipped) == 0 {
		return WalkForwardSchedule{}, fmt.Errorf("%w: schedule contains no complete or explicitly skipped windows", ErrInvalidExperiment)
	}
	fingerprint, err := fingerprintWalkForwardSchedule(schedule)
	if err != nil {
		return WalkForwardSchedule{}, fmt.Errorf("%w: fingerprint schedule: %v", ErrInvalidExperiment, err)
	}
	schedule.Fingerprint = fingerprint
	return schedule, nil
}

func validateWalkForwardIdentity(identity WalkForwardIdentity) error {
	for name, value := range map[string]string{
		"dataset fingerprint":        identity.DatasetFingerprint,
		"strategy fingerprint":       identity.StrategyFingerprint,
		"execution cost fingerprint": identity.ExecutionCostFingerprint,
	} {
		if len(value) != sha256.Size*2 {
			return fmt.Errorf("%s must be a 64-character SHA-256 digest", name)
		}
		if _, err := hex.DecodeString(value); err != nil {
			return fmt.Errorf("%s must be hexadecimal", name)
		}
	}
	if strings.TrimSpace(identity.EngineVersion) == "" || strings.TrimSpace(identity.MetricVersion) == "" {
		return fmt.Errorf("engine and metric versions are required")
	}
	if identity.EngineVersion != strings.TrimSpace(identity.EngineVersion) ||
		identity.MetricVersion != strings.TrimSpace(identity.MetricVersion) {
		return fmt.Errorf("engine and metric versions must be canonical")
	}
	return nil
}

func fingerprintWalkForwardWindow(identity WalkForwardIdentity, spec WalkForwardSpec, window WalkForwardWindow) (string, error) {
	payload := struct {
		Identity WalkForwardIdentity      `json:"identity"`
		Spec     WalkForwardSpec          `json:"spec"`
		Index    int                      `json:"index"`
		Range    backtest.EvaluationRange `json:"range"`
		Split    string                   `json:"split_fingerprint"`
		Leakage  string                   `json:"leakage_safe_fingerprint"`
	}{identity, spec, window.Index, window.Range, window.Split.Fingerprint, window.LeakageSafeSplit.Fingerprint}
	return hashWalkForwardPayload(payload)
}

func fingerprintWalkForwardSchedule(schedule WalkForwardSchedule) (string, error) {
	payload := struct {
		SchemaVersion int                        `json:"schema_version"`
		Identity      WalkForwardIdentity        `json:"identity"`
		SourceRange   backtest.EvaluationRange   `json:"source_range"`
		Scopes        []backtest.InstrumentScope `json:"scopes"`
		Spec          WalkForwardSpec            `json:"spec"`
		Windows       []WalkForwardWindow        `json:"windows"`
		Skipped       []SkippedWalkForwardWindow `json:"skipped_windows"`
	}{
		schedule.SchemaVersion, schedule.Identity, schedule.SourceRange, schedule.Scopes,
		schedule.Spec, schedule.Windows, schedule.Skipped,
	}
	return hashWalkForwardPayload(payload)
}

func hashWalkForwardPayload(value any) (string, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}

// ValidateWalkForwardSchedule rebuilds the deterministic schedule from its
// immutable inputs and rejects any payload whose windows, skipped records, or
// fingerprint differ from that canonical result.
func ValidateWalkForwardSchedule(schedule WalkForwardSchedule) error {
	if schedule.SchemaVersion != RollingWindowScheduleSchemaVersion {
		return fmt.Errorf("%w: unsupported walk-forward schedule schema version %d", ErrInvalidExperiment, schedule.SchemaVersion)
	}
	expected, err := BuildWalkForwardSchedule(schedule.Identity, schedule.SourceRange, schedule.Scopes, schedule.Spec)
	if err != nil {
		return fmt.Errorf("%w: rebuild walk-forward schedule: %v", ErrInvalidExperiment, err)
	}
	actualFingerprint, err := fingerprintWalkForwardSchedule(schedule)
	if err != nil {
		return fmt.Errorf("%w: fingerprint supplied walk-forward schedule: %v", ErrInvalidExperiment, err)
	}
	if schedule.Fingerprint == "" ||
		schedule.Fingerprint != actualFingerprint ||
		actualFingerprint != expected.Fingerprint {
		return fmt.Errorf("%w: walk-forward schedule fingerprint mismatch", ErrInvalidExperiment)
	}
	return nil
}
