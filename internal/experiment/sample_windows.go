package experiment

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
)

const (
	SampleWindowValidationSchemaVersion = 1
	MaxSampleWindows                    = 100000
)

// SampleWindow describes the information and label intervals for one
// observation. FeatureRange and OutcomeRange are half-open UTC intervals.
// AvailableAt is when every feature in FeatureRange is known and the sample's
// decision can be made. OutcomeRange must begin no earlier than AvailableAt.
type SampleWindow struct {
	SampleID     string        `json:"sample_id"`
	Partition    PartitionName `json:"partition"`
	FeatureRange UTCInterval   `json:"feature_range"`
	AvailableAt  time.Time     `json:"available_at"`
	OutcomeRange UTCInterval   `json:"outcome_range"`
}

// UTCInterval is a half-open interval [Start, End).
type UTCInterval struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
}

type SampleWindowRejection struct {
	SampleID  string        `json:"sample_id"`
	Partition PartitionName `json:"partition"`
	Reason    string        `json:"reason"`
}

type PartitionSampleCount struct {
	Partition PartitionName `json:"partition"`
	Accepted  int           `json:"accepted"`
	Rejected  int           `json:"rejected"`
}

type SampleWindowValidation struct {
	SchemaVersion      int                     `json:"schema_version"`
	DatasetFingerprint string                  `json:"dataset_fingerprint"`
	LeakageSplit       string                  `json:"leakage_safe_split_fingerprint"`
	Accepted           []SampleWindow          `json:"accepted"`
	Rejected           []SampleWindowRejection `json:"rejected"`
	Counts             []PartitionSampleCount  `json:"counts"`
	Fingerprint        string                  `json:"fingerprint"`
}

// ValidateSampleWindows enforces sample-specific temporal containment. A
// sample is accepted only when its complete feature interval is contained in
// the partition's usable range, its features are available by AvailableAt,
// and its complete outcome interval remains inside that same partition.
// Invalid individual windows are reported as rejected; malformed batches
// (duplicate/blank IDs, unknown partitions, or excessive size) fail closed.
func ValidateSampleWindows(split LeakageSafeSplit, samples []SampleWindow) (SampleWindowValidation, error) {
	if err := validateLeakageSafeSplit(split); err != nil {
		return SampleWindowValidation{}, fmt.Errorf("%w: validate leakage-safe split: %v", ErrInvalidExperiment, err)
	}
	if len(samples) == 0 || len(samples) > MaxSampleWindows {
		return SampleWindowValidation{}, fmt.Errorf("%w: sample window count must be between 1 and %d", ErrInvalidExperiment, MaxSampleWindows)
	}

	partitions := make(map[PartitionName]backtestRange, len(split.Partitions))
	for _, partition := range split.Partitions {
		partitions[partition.Name] = backtestRange{start: partition.UsableRange.Start, end: partition.UsableRange.End}
	}
	seen := make(map[string]struct{}, len(samples))
	ordered := append([]SampleWindow(nil), samples...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].SampleID < ordered[j].SampleID })
	for _, sample := range ordered {
		id := strings.TrimSpace(sample.SampleID)
		if id == "" {
			return SampleWindowValidation{}, fmt.Errorf("%w: sample ID must not be blank", ErrInvalidExperiment)
		}
		if _, exists := seen[id]; exists {
			return SampleWindowValidation{}, fmt.Errorf("%w: duplicate sample ID %q", ErrInvalidExperiment, id)
		}
		seen[id] = struct{}{}
		if _, exists := partitions[sample.Partition]; !exists {
			return SampleWindowValidation{}, fmt.Errorf("%w: sample %q references unknown partition %q", ErrInvalidExperiment, id, sample.Partition)
		}
	}

	result := SampleWindowValidation{
		SchemaVersion:      SampleWindowValidationSchemaVersion,
		DatasetFingerprint: split.DatasetFingerprint,
		LeakageSplit:       split.Fingerprint,
		Accepted:           make([]SampleWindow, 0, len(samples)),
		Rejected:           make([]SampleWindowRejection, 0),
		Counts: []PartitionSampleCount{
			{Partition: PartitionTrain},
			{Partition: PartitionValidation},
			{Partition: PartitionTest},
		},
	}
	countIndex := map[PartitionName]int{
		PartitionTrain: 0, PartitionValidation: 1, PartitionTest: 2,
	}
	for _, sample := range ordered {
		reason := validateSampleWindow(sample, partitions[sample.Partition])
		count := &result.Counts[countIndex[sample.Partition]]
		if reason == "" {
			result.Accepted = append(result.Accepted, sample)
			count.Accepted++
		} else {
			result.Rejected = append(result.Rejected, SampleWindowRejection{
				SampleID: sample.SampleID, Partition: sample.Partition, Reason: reason,
			})
			count.Rejected++
		}
	}
	fingerprint, err := fingerprintSampleWindowValidation(result)
	if err != nil {
		return SampleWindowValidation{}, fmt.Errorf("%w: fingerprint sample validation: %v", ErrInvalidExperiment, err)
	}
	result.Fingerprint = fingerprint
	return result, nil
}

type backtestRange struct {
	start time.Time
	end   time.Time
}

func validateSampleWindow(sample SampleWindow, partition backtestRange) string {
	if err := sample.FeatureRange.validate(); err != nil {
		return "invalid feature range: " + err.Error()
	}
	if err := sample.OutcomeRange.validate(); err != nil {
		return "invalid outcome range: " + err.Error()
	}
	if err := validateSampleTimestamp(sample.AvailableAt); err != nil {
		return "invalid availability timestamp: " + err.Error()
	}
	if sample.FeatureRange.Start.Before(partition.start) || sample.FeatureRange.End.After(partition.end) {
		return "feature interval crosses partition usable range"
	}
	if sample.AvailableAt.Before(sample.FeatureRange.End) {
		return "features are not fully available at decision time"
	}
	if sample.AvailableAt.Before(partition.start) || !sample.AvailableAt.Before(partition.end) {
		return "decision time is outside partition usable range"
	}
	if sample.OutcomeRange.Start.Before(sample.AvailableAt) {
		return "outcome interval begins before features are available"
	}
	if sample.OutcomeRange.Start.Before(partition.start) || sample.OutcomeRange.End.After(partition.end) {
		return "outcome interval crosses partition usable range"
	}
	return ""
}

func (r UTCInterval) validate() error {
	if err := validateSampleTimestamp(r.Start); err != nil {
		return fmt.Errorf("start: %w", err)
	}
	if err := validateSampleTimestamp(r.End); err != nil {
		return fmt.Errorf("end: %w", err)
	}
	if !r.Start.Before(r.End) {
		return fmt.Errorf("interval start must precede end")
	}
	return nil
}

func validateSampleTimestamp(value time.Time) error {
	if value.IsZero() {
		return fmt.Errorf("timestamp is required")
	}
	_, offset := value.Zone()
	if offset != 0 {
		return fmt.Errorf("timestamp must be UTC")
	}
	return nil
}

func validateLeakageSafeSplit(split LeakageSafeSplit) error {
	if split.SchemaVersion != LeakageSafeSplitSchemaVersion || len(split.Partitions) != 3 {
		return fmt.Errorf("unsupported or incomplete leakage-safe split")
	}
	if len(split.DatasetFingerprint) != sha256.Size*2 {
		return fmt.Errorf("dataset fingerprint must be a SHA-256 digest")
	}
	if _, err := hex.DecodeString(split.DatasetFingerprint); err != nil {
		return fmt.Errorf("dataset fingerprint is not hexadecimal")
	}
	if len(split.SourceSplit) != sha256.Size*2 {
		return fmt.Errorf("source split fingerprint must be a SHA-256 digest")
	}
	if _, err := hex.DecodeString(split.SourceSplit); err != nil {
		return fmt.Errorf("source split fingerprint is not hexadecimal")
	}
	if err := split.Policy.Validate(); err != nil {
		return fmt.Errorf("purge/embargo policy: %w", err)
	}
	expected, err := fingerprintLeakageSafeSplit(split)
	if err != nil {
		return err
	}
	if split.Fingerprint == "" || split.Fingerprint != expected {
		return fmt.Errorf("leakage-safe split fingerprint mismatch")
	}
	names := []PartitionName{PartitionTrain, PartitionValidation, PartitionTest}
	for i, name := range names {
		partition := split.Partitions[i]
		if partition.Name != name {
			return fmt.Errorf("partition %d must be %q", i, name)
		}
		if err := partition.SourceRange.Validate(); err != nil {
			return fmt.Errorf("partition %s source range: %w", name, err)
		}
		if err := partition.UsableRange.Validate(); err != nil {
			return fmt.Errorf("partition %s usable range: %w", name, err)
		}
		if partition.UsableRange.Start.Before(partition.SourceRange.Start) ||
			partition.UsableRange.End.After(partition.SourceRange.End) {
			return fmt.Errorf("partition %s usable range exceeds source range", name)
		}
		if i > 0 && !split.Partitions[i-1].SourceRange.End.Equal(partition.SourceRange.Start) {
			return fmt.Errorf("source partitions are not contiguous")
		}
	}
	return nil
}

func fingerprintSampleWindowValidation(result SampleWindowValidation) (string, error) {
	payload := struct {
		SchemaVersion      int                     `json:"schema_version"`
		DatasetFingerprint string                  `json:"dataset_fingerprint"`
		LeakageSplit       string                  `json:"leakage_safe_split_fingerprint"`
		Accepted           []SampleWindow          `json:"accepted"`
		Rejected           []SampleWindowRejection `json:"rejected"`
		Counts             []PartitionSampleCount  `json:"counts"`
	}{
		SchemaVersion:      result.SchemaVersion,
		DatasetFingerprint: result.DatasetFingerprint,
		LeakageSplit:       result.LeakageSplit,
		Accepted:           result.Accepted,
		Rejected:           result.Rejected,
		Counts:             result.Counts,
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}


// BuildTradeSampleWindows derives one realized-outcome sample per executed
// trade. Partition assignment uses the original source ranges so observations
// in purge/embargo exclusions remain visible to ValidateSampleWindows as
// rejected samples instead of being silently dropped.
//
// This builder intentionally covers realized trades only. Portfolio-rejected
// signals have no realized trade outcome and require a separate labeling
// policy; they are never synthesized as zero-return samples here.
func BuildTradeSampleWindows(
	split LeakageSafeSplit,
	simulation backtest.PortfolioSimulationResult,
) ([]SampleWindow, error) {
	if err := validateLeakageSafeSplit(split); err != nil {
		return nil, fmt.Errorf("%w: validate leakage-safe split: %v", ErrInvalidExperiment, err)
	}
	if simulation.DatasetFingerprint == "" || simulation.DatasetFingerprint != split.DatasetFingerprint {
		return nil, fmt.Errorf("%w: simulation dataset fingerprint does not match leakage-safe split", ErrInvalidExperiment)
	}
	if err := simulation.Validate(); err != nil {
		return nil, fmt.Errorf("%w: validate portfolio simulation result: %v", ErrInvalidExperiment, err)
	}
	if len(simulation.Trades) == 0 {
		return nil, fmt.Errorf("%w: no realized trades are available for sample-window construction", ErrInvalidExperiment)
	}

	windows := make([]SampleWindow, 0, len(simulation.Trades))
	seenCandidates := make(map[string]struct{}, len(simulation.Trades))
	for i, trade := range simulation.Trades {
		if err := trade.Validate(); err != nil {
			return nil, fmt.Errorf("%w: trade %d: %v", ErrInvalidExperiment, i, err)
		}
		candidateID := strings.TrimSpace(trade.CandidateID)
		if candidateID == "" || candidateID != trade.CandidateID {
			return nil, fmt.Errorf("%w: trade %d has no canonical candidate identity", ErrInvalidExperiment, i)
		}
		if trade.FeatureRangeStart.IsZero() || trade.FeatureRangeEnd.IsZero() || trade.AvailableAt.IsZero() {
			return nil, fmt.Errorf("%w: trade %q has no complete feature provenance", ErrInvalidExperiment, trade.TradeID)
		}
		if _, exists := seenCandidates[candidateID]; exists {
			return nil, fmt.Errorf("%w: duplicate realized outcome for candidate %q", ErrInvalidExperiment, candidateID)
		}
		seenCandidates[candidateID] = struct{}{}

		var assigned PartitionName
		matches := 0
		for _, partition := range split.Partitions {
			if !trade.AvailableAt.Before(partition.SourceRange.Start) &&
				trade.AvailableAt.Before(partition.SourceRange.End) {
				assigned = partition.Name
				matches++
			}
		}
		if matches != 1 {
			return nil, fmt.Errorf("%w: trade %q availability timestamp does not belong to exactly one source partition", ErrInvalidExperiment, trade.TradeID)
		}

		windows = append(windows, SampleWindow{
			SampleID:  candidateID,
			Partition: assigned,
			FeatureRange: UTCInterval{
				Start: trade.FeatureRangeStart,
				End:   trade.FeatureRangeEnd,
			},
			AvailableAt: trade.AvailableAt,
			OutcomeRange: UTCInterval{
				Start: trade.EntryAt,
				End:   trade.ExitAt,
			},
		})
	}

	sort.Slice(windows, func(i, j int) bool {
		return windows[i].SampleID < windows[j].SampleID
	})
	return windows, nil
}
