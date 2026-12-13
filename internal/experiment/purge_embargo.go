package experiment

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
)

const LeakageSafeSplitSchemaVersion = 1

// PurgeEmbargoPolicy is an explicit, fixed-duration leakage-control policy.
// Durations are applied conservatively at every chronological partition edge.
type PurgeEmbargoPolicy struct {
	PurgeDuration   time.Duration `json:"purge_duration"`
	EmbargoDuration time.Duration `json:"embargo_duration"`
}

func (p PurgeEmbargoPolicy) Validate() error {
	if p.PurgeDuration < 0 || p.EmbargoDuration < 0 {
		return fmt.Errorf("%w: purge and embargo durations must not be negative", ErrInvalidExperiment)
	}
	return nil
}

type LeakageSafePartition struct {
	Name              PartitionName             `json:"name"`
	SourceRange       backtest.EvaluationRange  `json:"source_range"`
	UsableRange       backtest.EvaluationRange  `json:"usable_range"`
	PurgedRange       *backtest.EvaluationRange `json:"purged_range,omitempty"`
	EmbargoedRange    *backtest.EvaluationRange `json:"embargoed_range,omitempty"`
	CandleCount       int64                     `json:"candle_count"`
	ScopeCandleCounts []ScopeCandleCount        `json:"scope_candle_counts"`
}

type LeakageSafeSplit struct {
	SchemaVersion      int                    `json:"schema_version"`
	DatasetFingerprint string                 `json:"dataset_fingerprint"`
	SourceSplit        string                 `json:"source_split_fingerprint"`
	Policy             PurgeEmbargoPolicy     `json:"policy"`
	Partitions         []LeakageSafePartition `json:"partitions"`
	Fingerprint        string                 `json:"fingerprint"`
}

// ApplyPurgeEmbargo shrinks each chronological partition into a conservative
// usable interval. Purge removes the tail before each partition end; embargo
// removes the head after each partition start. This is a fixed-duration
// boundary policy, not a substitute for sample-specific label-window checks.
func ApplyPurgeEmbargo(split ChronologicalSplit, policy PurgeEmbargoPolicy) (LeakageSafeSplit, error) {
	if err := policy.Validate(); err != nil {
		return LeakageSafeSplit{}, err
	}
	if split.SchemaVersion != ChronologicalSplitSchemaVersion || len(split.Partitions) != 3 {
		return LeakageSafeSplit{}, fmt.Errorf("%w: unsupported or incomplete chronological split", ErrInvalidExperiment)
	}
	expected, err := fingerprintChronologicalSplit(split)
	if err != nil {
		return LeakageSafeSplit{}, fmt.Errorf("%w: validate source split fingerprint: %v", ErrInvalidExperiment, err)
	}
	if split.Fingerprint == "" || split.Fingerprint != expected {
		return LeakageSafeSplit{}, fmt.Errorf("%w: chronological split fingerprint mismatch", ErrInvalidExperiment)
	}

	commonInterval := int64(0)
	scopes := append([]backtest.InstrumentScope(nil), split.Scopes...)
	sort.Slice(scopes, func(i, j int) bool {
		if scopes[i].InstrumentID != scopes[j].InstrumentID {
			return scopes[i].InstrumentID < scopes[j].InstrumentID
		}
		if scopes[i].VenueID != scopes[j].VenueID {
			return scopes[i].VenueID < scopes[j].VenueID
		}
		if scopes[i].MarketType != scopes[j].MarketType {
			return scopes[i].MarketType < scopes[j].MarketType
		}
		return scopes[i].Timeframe < scopes[j].Timeframe
	})
	for _, scope := range scopes {
		seconds, err := timeframeSeconds(scope.Timeframe)
		if err != nil {
			return LeakageSafeSplit{}, fmt.Errorf("%w: timeframe: %v", ErrInvalidExperiment, err)
		}
		if commonInterval == 0 {
			commonInterval = seconds
		} else {
			commonInterval, err = leastCommonMultiple(commonInterval, seconds)
			if err != nil {
				return LeakageSafeSplit{}, fmt.Errorf("%w: common interval: %v", ErrInvalidExperiment, err)
			}
		}
	}
	if commonInterval <= 0 || commonInterval > math.MaxInt64/int64(time.Second) {
		return LeakageSafeSplit{}, fmt.Errorf("%w: common interval is outside supported duration", ErrInvalidExperiment)
	}
	alignment := time.Duration(commonInterval) * time.Second
	if policy.PurgeDuration%alignment != 0 || policy.EmbargoDuration%alignment != 0 {
		return LeakageSafeSplit{}, fmt.Errorf("%w: purge and embargo durations must align to the common timeframe interval", ErrInvalidExperiment)
	}

	result := LeakageSafeSplit{
		SchemaVersion:      LeakageSafeSplitSchemaVersion,
		DatasetFingerprint: split.DatasetFingerprint,
		SourceSplit:        split.Fingerprint,
		Policy:             policy,
		Partitions:         make([]LeakageSafePartition, len(split.Partitions)),
	}
	for i, source := range split.Partitions {
		start, end := source.Range.Start, source.Range.End
		var embargoed, purged *backtest.EvaluationRange
		if i > 0 && policy.EmbargoDuration > 0 {
			embargoEnd := start.Add(policy.EmbargoDuration)
			if !embargoEnd.Before(end) {
				return LeakageSafeSplit{}, fmt.Errorf("%w: embargo empties partition %s", ErrInvalidExperiment, source.Name)
			}
			embargoed = &backtest.EvaluationRange{Start: start, End: embargoEnd}
			start = embargoEnd
		}
		if i < len(split.Partitions)-1 && policy.PurgeDuration > 0 {
			purgeStart := end.Add(-policy.PurgeDuration)
			if !start.Before(purgeStart) {
				return LeakageSafeSplit{}, fmt.Errorf("%w: purge and embargo empty partition %s", ErrInvalidExperiment, source.Name)
			}
			purged = &backtest.EvaluationRange{Start: purgeStart, End: end}
			end = purgeStart
		}
		if !start.Before(end) {
			return LeakageSafeSplit{}, fmt.Errorf("%w: no usable observations remain in partition %s", ErrInvalidExperiment, source.Name)
		}
		usable := backtest.EvaluationRange{Start: start, End: end}
		partition := LeakageSafePartition{
			Name: source.Name, SourceRange: source.Range, UsableRange: usable,
			PurgedRange: purged, EmbargoedRange: embargoed,
			ScopeCandleCounts: make([]ScopeCandleCount, 0, len(scopes)),
		}
		duration := usable.End.Sub(usable.Start)
		for _, scope := range scopes {
			seconds, _ := timeframeSeconds(scope.Timeframe)
			interval := time.Duration(seconds) * time.Second
			if duration%interval != 0 {
				return LeakageSafeSplit{}, fmt.Errorf("%w: usable range is not aligned to %s", ErrInvalidExperiment, scope.Timeframe)
			}
			count := int64(duration / interval)
			if count > math.MaxInt64-partition.CandleCount {
				return LeakageSafeSplit{}, fmt.Errorf("%w: candle count overflow", ErrExperimentTooLarge)
			}
			partition.CandleCount += count
			partition.ScopeCandleCounts = append(partition.ScopeCandleCounts, ScopeCandleCount{Scope: scope, Count: count})
		}
		result.Partitions[i] = partition
	}
	result.Fingerprint, err = fingerprintLeakageSafeSplit(result)
	if err != nil {
		return LeakageSafeSplit{}, fmt.Errorf("%w: fingerprint leakage-safe split: %v", ErrInvalidExperiment, err)
	}
	return result, nil
}

func fingerprintLeakageSafeSplit(split LeakageSafeSplit) (string, error) {
	payload := struct {
		SchemaVersion      int                    `json:"schema_version"`
		DatasetFingerprint string                 `json:"dataset_fingerprint"`
		SourceSplit        string                 `json:"source_split_fingerprint"`
		Policy             PurgeEmbargoPolicy     `json:"policy"`
		Partitions         []LeakageSafePartition `json:"partitions"`
	}{split.SchemaVersion, split.DatasetFingerprint, split.SourceSplit, split.Policy, split.Partitions}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}
