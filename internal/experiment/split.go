package experiment

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
)

const (
	ChronologicalSplitSchemaVersion = 1
	SplitBasisPointsTotal           = 10000
)

type PartitionName string

const (
	PartitionTrain      PartitionName = "train"
	PartitionValidation PartitionName = "validation"
	PartitionTest       PartitionName = "test"
)

type SplitRatios struct {
	TrainBPS      int `json:"train_bps"`
	ValidationBPS int `json:"validation_bps"`
	TestBPS       int `json:"test_bps"`
}

func DefaultSplitRatios() SplitRatios {
	return SplitRatios{TrainBPS: 7000, ValidationBPS: 1500, TestBPS: 1500}
}

func (r SplitRatios) Validate() error {
	if r.TrainBPS <= 0 || r.ValidationBPS <= 0 || r.TestBPS <= 0 {
		return errors.New("train, validation, and test ratios must all be positive")
	}
	if r.TrainBPS > SplitBasisPointsTotal || r.ValidationBPS > SplitBasisPointsTotal || r.TestBPS > SplitBasisPointsTotal {
		return errors.New("each split ratio must not exceed 10000 basis points")
	}
	if r.TrainBPS+r.ValidationBPS+r.TestBPS != SplitBasisPointsTotal {
		return errors.New("train, validation, and test ratios must sum to 10000 basis points")
	}
	return nil
}

type ScopeCandleCount struct {
	Scope backtest.InstrumentScope `json:"scope"`
	Count int64                    `json:"count"`
}

type TemporalPartition struct {
	Name              PartitionName            `json:"name"`
	Range             backtest.EvaluationRange `json:"range"`
	CandleCount       int64                    `json:"candle_count"`
	ScopeCandleCounts []ScopeCandleCount       `json:"scope_candle_counts"`
}

type ChronologicalSplit struct {
	SchemaVersion      int                        `json:"schema_version"`
	DatasetFingerprint string                     `json:"dataset_fingerprint"`
	SourceRange        backtest.EvaluationRange   `json:"source_range"`
	Scopes             []backtest.InstrumentScope `json:"scopes"`
	Ratios             SplitRatios                `json:"ratios"`
	Partitions         []TemporalPartition        `json:"partitions"`
	Fingerprint        string                     `json:"fingerprint"`
}

// BuildChronologicalSplit creates deterministic, contiguous, half-open
// train/validation/test ranges over one immutable dataset identity. Boundaries
// are aligned to the least common multiple of every scope's candle interval,
// so a split never cuts through a candle in any declared timeframe.
func BuildChronologicalSplit(
	datasetFingerprint string,
	sourceRange backtest.EvaluationRange,
	scopes []backtest.InstrumentScope,
	ratios SplitRatios,
) (ChronologicalSplit, error) {
	if len(datasetFingerprint) != sha256.Size*2 {
		return ChronologicalSplit{}, fmt.Errorf("%w: dataset fingerprint must be a 64-character SHA-256 digest", ErrInvalidExperiment)
	}
	if _, err := hex.DecodeString(datasetFingerprint); err != nil {
		return ChronologicalSplit{}, fmt.Errorf("%w: dataset fingerprint must be hexadecimal", ErrInvalidExperiment)
	}
	if err := sourceRange.Validate(); err != nil {
		return ChronologicalSplit{}, fmt.Errorf("%w: source range: %v", ErrInvalidExperiment, err)
	}
	if err := ratios.Validate(); err != nil {
		return ChronologicalSplit{}, fmt.Errorf("%w: split ratios: %v", ErrInvalidExperiment, err)
	}
	if len(scopes) == 0 {
		return ChronologicalSplit{}, fmt.Errorf("%w: at least one dataset scope is required", ErrInvalidExperiment)
	}

	normalizedRange := backtest.EvaluationRange{Start: sourceRange.Start.UTC(), End: sourceRange.End.UTC()}
	normalizedScopes := append([]backtest.InstrumentScope(nil), scopes...)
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

	intervals := make([]int64, len(normalizedScopes))
	type seriesKey struct {
		instrumentID string
		timeframe    string
	}
	seenSeries := make(map[seriesKey]struct{}, len(normalizedScopes))
	commonInterval := int64(0)
	for i, scope := range normalizedScopes {
		if err := scope.Validate(); err != nil {
			return ChronologicalSplit{}, fmt.Errorf("%w: scope %d: %v", ErrInvalidExperiment, i, err)
		}
		key := seriesKey{instrumentID: scope.InstrumentID, timeframe: scope.Timeframe}
		if _, exists := seenSeries[key]; exists {
			return ChronologicalSplit{}, fmt.Errorf("%w: duplicate instrument/timeframe dataset scope", ErrInvalidExperiment)
		}
		seenSeries[key] = struct{}{}

		interval, err := timeframeSeconds(scope.Timeframe)
		if err != nil {
			return ChronologicalSplit{}, fmt.Errorf("%w: scope %d timeframe: %v", ErrInvalidExperiment, i, err)
		}
		if !isSplitBoundaryAligned(normalizedRange.Start, scope.Timeframe, interval) ||
			!isSplitBoundaryAligned(normalizedRange.End, scope.Timeframe, interval) {
			return ChronologicalSplit{}, fmt.Errorf("%w: source range boundaries must align to timeframe %s", ErrInvalidExperiment, scope.Timeframe)
		}
		intervals[i] = interval
		if commonInterval == 0 {
			commonInterval = interval
		} else {
			commonInterval, err = leastCommonMultiple(commonInterval, interval)
			if err != nil {
				return ChronologicalSplit{}, fmt.Errorf("%w: common timeframe interval: %v", ErrInvalidExperiment, err)
			}
		}
	}

	if commonInterval <= 0 || commonInterval > math.MaxInt64/int64(time.Second) {
		return ChronologicalSplit{}, fmt.Errorf("%w: common timeframe interval exceeds supported duration", ErrInvalidExperiment)
	}
	commonDuration := time.Duration(commonInterval) * time.Second
	duration := normalizedRange.End.Sub(normalizedRange.Start)
	if duration <= 0 || duration%commonDuration != 0 {
		return ChronologicalSplit{}, fmt.Errorf("%w: source range is not divisible by the common timeframe interval", ErrInvalidExperiment)
	}
	totalUnits := int64(duration / commonDuration)
	if totalUnits < 3 {
		return ChronologicalSplit{}, fmt.Errorf("%w: source range must contain at least three common timeframe intervals", ErrInvalidExperiment)
	}

	trainUnits := floorRatio(totalUnits, ratios.TrainBPS)
	validationUnits := floorRatio(totalUnits, ratios.ValidationBPS)
	testUnits := totalUnits - trainUnits - validationUnits
	if trainUnits < 1 || validationUnits < 1 || testUnits < 1 {
		return ChronologicalSplit{}, fmt.Errorf("%w: source range is too short for non-empty train, validation, and test partitions", ErrInvalidExperiment)
	}

	trainEnd := normalizedRange.Start.Add(time.Duration(trainUnits) * commonDuration)
	validationEnd := trainEnd.Add(time.Duration(validationUnits) * commonDuration)
	ranges := []backtest.EvaluationRange{
		{Start: normalizedRange.Start, End: trainEnd},
		{Start: trainEnd, End: validationEnd},
		{Start: validationEnd, End: normalizedRange.End},
	}
	names := []PartitionName{PartitionTrain, PartitionValidation, PartitionTest}

	partitions := make([]TemporalPartition, len(ranges))
	for i, partitionRange := range ranges {
		partition := TemporalPartition{
			Name:              names[i],
			Range:             partitionRange,
			ScopeCandleCounts: make([]ScopeCandleCount, 0, len(normalizedScopes)),
		}
		partitionDuration := partitionRange.End.Sub(partitionRange.Start)
		for scopeIndex, scope := range normalizedScopes {
			interval := time.Duration(intervals[scopeIndex]) * time.Second
			if partitionDuration <= 0 || partitionDuration%interval != 0 {
				return ChronologicalSplit{}, fmt.Errorf("%w: partition %s is not aligned to scope timeframe %s", ErrInvalidExperiment, names[i], scope.Timeframe)
			}
			count := int64(partitionDuration / interval)
			if count > math.MaxInt64-partition.CandleCount {
				return ChronologicalSplit{}, fmt.Errorf("%w: partition candle count overflows", ErrExperimentTooLarge)
			}
			partition.CandleCount += count
			partition.ScopeCandleCounts = append(partition.ScopeCandleCounts, ScopeCandleCount{Scope: scope, Count: count})
		}
		partitions[i] = partition
	}

	split := ChronologicalSplit{
		SchemaVersion:      ChronologicalSplitSchemaVersion,
		DatasetFingerprint: strings.ToLower(datasetFingerprint),
		SourceRange:        normalizedRange,
		Scopes:             normalizedScopes,
		Ratios:             ratios,
		Partitions:         partitions,
	}
	fingerprint, err := fingerprintChronologicalSplit(split)
	if err != nil {
		return ChronologicalSplit{}, fmt.Errorf("%w: fingerprint split: %v", ErrInvalidExperiment, err)
	}
	split.Fingerprint = fingerprint
	return split, nil
}

func fingerprintChronologicalSplit(split ChronologicalSplit) (string, error) {
	payload := struct {
		SchemaVersion      int                        `json:"schema_version"`
		DatasetFingerprint string                     `json:"dataset_fingerprint"`
		SourceRange        backtest.EvaluationRange   `json:"source_range"`
		Scopes             []backtest.InstrumentScope `json:"scopes"`
		Ratios             SplitRatios                `json:"ratios"`
		Partitions         []TemporalPartition        `json:"partitions"`
	}{
		SchemaVersion: split.SchemaVersion, DatasetFingerprint: split.DatasetFingerprint,
		SourceRange: split.SourceRange, Scopes: split.Scopes, Ratios: split.Ratios,
		Partitions: split.Partitions,
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}

func floorRatio(units int64, basisPoints int) int64 {
	return (units/SplitBasisPointsTotal)*int64(basisPoints) +
		(units%SplitBasisPointsTotal)*int64(basisPoints)/SplitBasisPointsTotal
}

func timeframeSeconds(value string) (int64, error) {
	if len(value) < 2 {
		return 0, errors.New("invalid timeframe")
	}
	amount, err := strconv.ParseInt(value[:len(value)-1], 10, 64)
	if err != nil || amount <= 0 {
		return 0, errors.New("timeframe amount must be a positive integer")
	}
	var multiplier int64
	switch value[len(value)-1] {
	case 'm':
		multiplier = 60
	case 'h':
		multiplier = 60 * 60
	case 'd':
		multiplier = 24 * 60 * 60
	case 'w':
		multiplier = 7 * 24 * 60 * 60
	default:
		return 0, errors.New("unsupported timeframe unit")
	}
	if amount > math.MaxInt64/multiplier {
		return 0, errors.New("timeframe interval overflows")
	}
	return amount * multiplier, nil
}

func isSplitBoundaryAligned(value time.Time, timeframe string, intervalSeconds int64) bool {
	if value.Nanosecond() != 0 {
		return false
	}
	if strings.HasSuffix(timeframe, "w") {
		return value.Weekday() == time.Monday && value.Hour() == 0 && value.Minute() == 0 && value.Second() == 0
	}
	return value.Unix()%intervalSeconds == 0
}

func leastCommonMultiple(left, right int64) (int64, error) {
	divisor := greatestCommonDivisor(left, right)
	reduced := left / divisor
	if reduced > math.MaxInt64/right {
		return 0, errors.New("least common multiple overflows")
	}
	return reduced * right, nil
}

func greatestCommonDivisor(left, right int64) int64 {
	for right != 0 {
		left, right = right, left%right
	}
	return left
}
