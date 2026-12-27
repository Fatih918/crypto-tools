package experiment

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/Fatih918/crypto-tools/internal/backtest"
)

const ResearchComparisonCohortSchemaVersion = 1

// ResearchComparisonIdentity contains the dimensions that must match before
// run results can be compared. Evaluation ranges and strategy parameters are
// intentionally excluded: walk-forward windows and parameter trials differ
// on those dimensions by design.
type ResearchComparisonIdentity struct {
	Strategy                  backtest.StrategyIdentity  `json:"strategy"`
	ImplementationID          string                     `json:"implementation_id"`
	DatasetFingerprint        string                     `json:"dataset_fingerprint"`
	ScopeFingerprint          string                     `json:"scope_fingerprint"`
	UniversePolicyFingerprint string                     `json:"universe_policy_fingerprint"`
	ExecutionFingerprint      string                     `json:"execution_fingerprint"`
	CostFingerprint           string                     `json:"cost_fingerprint"`
	PortfolioFingerprint      string                     `json:"portfolio_fingerprint"`
	EngineVersion             string                     `json:"engine_version"`
	MetricPolicy              backtest.PerformancePolicy `json:"metric_policy"`
}

func (i ResearchComparisonIdentity) Validate() error {
	if err := i.Strategy.Validate(); err != nil {
		return fmt.Errorf("strategy identity: %w", err)
	}
	if strings.TrimSpace(i.ImplementationID) == "" || strings.TrimSpace(i.EngineVersion) == "" {
		return errors.New("implementation ID and engine version are required")
	}
	for name, value := range map[string]string{
		"dataset":         i.DatasetFingerprint,
		"scope":           i.ScopeFingerprint,
		"universe policy": i.UniversePolicyFingerprint,
		"execution":       i.ExecutionFingerprint,
		"cost":            i.CostFingerprint,
		"portfolio":       i.PortfolioFingerprint,
	} {
		if !isResearchComparisonSHA256(value) {
			return fmt.Errorf("%s fingerprint must be a lowercase SHA-256 digest", name)
		}
	}
	if err := i.MetricPolicy.Validate(); err != nil {
		return fmt.Errorf("metric policy: %w", err)
	}
	return nil
}

// Fingerprint returns the deterministic compatibility identity. The caller
// must derive every component fingerprint from an integrity-verified source
// run manifest, not from UI-supplied metadata.
func (i ResearchComparisonIdentity) Fingerprint() (string, error) {
	if err := i.Validate(); err != nil {
		return "", err
	}
	payload, err := json.Marshal(i)
	if err != nil {
		return "", fmt.Errorf("encode research comparison identity: %w", err)
	}
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:]), nil
}

type ResearchComparisonSource struct {
	SourceID            string `json:"source_id"`
	IdentityFingerprint string `json:"identity_fingerprint"`
	InputFingerprint    string `json:"input_fingerprint"`
	ResultFingerprint   string `json:"result_fingerprint"`
	EvidenceFingerprint string `json:"evidence_fingerprint"`
}

type ResearchComparisonCohort struct {
	SchemaVersion       int                        `json:"schema_version"`
	IdentityFingerprint string                     `json:"identity_fingerprint"`
	Sources             []ResearchComparisonSource `json:"sources"`
	Fingerprint         string                     `json:"fingerprint"`
}

// BuildResearchComparisonCohort creates a stable, evidence-backed set of
// comparable runs. It does not calculate or rank performance metrics.
func BuildResearchComparisonCohort(identity ResearchComparisonIdentity, sources []ResearchComparisonSource) (ResearchComparisonCohort, error) {
	identityFingerprint, err := identity.Fingerprint()
	if err != nil {
		return ResearchComparisonCohort{}, fmt.Errorf("comparison identity: %w", err)
	}
	if len(sources) < 2 {
		return ResearchComparisonCohort{}, errors.New("at least two sources are required for comparison")
	}
	ordered := append([]ResearchComparisonSource(nil), sources...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].SourceID < ordered[j].SourceID })
	for index, source := range ordered {
		if strings.TrimSpace(source.SourceID) == "" {
			return ResearchComparisonCohort{}, fmt.Errorf("source %d has no source ID", index)
		}
		if index > 0 && ordered[index-1].SourceID == source.SourceID {
			return ResearchComparisonCohort{}, fmt.Errorf("duplicate comparison source %q", source.SourceID)
		}
		if source.IdentityFingerprint != identityFingerprint {
			return ResearchComparisonCohort{}, fmt.Errorf("source %s compatibility identity does not match cohort", source.SourceID)
		}
		for name, value := range map[string]string{
			"input":    source.InputFingerprint,
			"result":   source.ResultFingerprint,
			"evidence": source.EvidenceFingerprint,
		} {
			if !isResearchComparisonSHA256(value) {
				return ResearchComparisonCohort{}, fmt.Errorf("source %s %s fingerprint must be a lowercase SHA-256 digest", source.SourceID, name)
			}
		}
	}
	payload := struct {
		SchemaVersion       int                        `json:"schema_version"`
		IdentityFingerprint string                     `json:"identity_fingerprint"`
		Sources             []ResearchComparisonSource `json:"sources"`
	}{
		SchemaVersion:       ResearchComparisonCohortSchemaVersion,
		IdentityFingerprint: identityFingerprint,
		Sources:             ordered,
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return ResearchComparisonCohort{}, fmt.Errorf("encode research comparison cohort: %w", err)
	}
	sum := sha256.Sum256(encoded)
	return ResearchComparisonCohort{
		SchemaVersion:       payload.SchemaVersion,
		IdentityFingerprint: identityFingerprint,
		Sources:             ordered,
		Fingerprint:         hex.EncodeToString(sum[:]),
	}, nil
}

func isResearchComparisonSHA256(value string) bool {
	if len(value) != sha256.Size*2 || value != strings.ToLower(value) {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}
