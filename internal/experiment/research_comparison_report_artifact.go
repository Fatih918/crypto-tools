package experiment

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"

	"github.com/Fatih918/crypto-tools/internal/backtest"
)

const ResearchComparisonReportArtifactSchemaVersion = 1

// ResearchComparisonReportArtifact is the immutable, reproducible envelope
// persisted for a comparison cohort. Source metrics must be loaded from
// integrity-verified M13 result/evidence repositories before construction.
type ResearchComparisonReportArtifact struct {
	SchemaVersion int                              `json:"schema_version"`
	Identity      ResearchComparisonIdentity       `json:"identity"`
	Cohort        ResearchComparisonCohort         `json:"cohort"`
	Sources       []ResearchComparisonMetricsSource `json:"sources"`
	Report        ResearchComparisonMetricsReport   `json:"report"`
	Fingerprint   string                            `json:"fingerprint"`
}

// BuildResearchComparisonReportArtifact builds and fingerprints the complete
// comparison artifact using canonical cohort source order.
func BuildResearchComparisonReportArtifact(
	identity ResearchComparisonIdentity,
	cohort ResearchComparisonCohort,
	sources []ResearchComparisonMetricsSource,
) (ResearchComparisonReportArtifact, error) {
	report, err := BuildResearchComparisonMetrics(identity, cohort, sources)
	if err != nil {
		return ResearchComparisonReportArtifact{}, err
	}
	byID := make(map[string]ResearchComparisonMetricsSource, len(sources))
	for _, source := range sources {
		byID[source.Source.SourceID] = source
	}
	ordered := make([]ResearchComparisonMetricsSource, 0, len(cohort.Sources))
	for _, reference := range cohort.Sources {
		source, ok := byID[reference.SourceID]
		if !ok {
			return ResearchComparisonReportArtifact{}, fmt.Errorf("comparison source %s is missing", reference.SourceID)
		}
		ordered = append(ordered, source)
	}
	artifact := ResearchComparisonReportArtifact{
		SchemaVersion: ResearchComparisonReportArtifactSchemaVersion,
		Identity: identity,
		Cohort: cohort,
		Sources: ordered,
		Report: report,
	}
	fingerprint, err := artifact.calculateFingerprint()
	if err != nil {
		return ResearchComparisonReportArtifact{}, err
	}
	artifact.Fingerprint = fingerprint
	return artifact, nil
}

// Validate recomputes every derived value and the artifact fingerprint.
func (a ResearchComparisonReportArtifact) Validate() error {
	if a.SchemaVersion != ResearchComparisonReportArtifactSchemaVersion {
		return errors.New("unsupported comparison report artifact schema")
	}
	report, err := BuildResearchComparisonMetrics(a.Identity, a.Cohort, a.Sources)
	if err != nil {
		return fmt.Errorf("validate comparison report metrics: %w", err)
	}
	if !reflect.DeepEqual(report, a.Report) {
		return errors.New("comparison report differs from its source metrics")
	}
	fingerprint, err := a.calculateFingerprint()
	if err != nil {
		return err
	}
	if !isResearchComparisonSHA256(a.Fingerprint) || fingerprint != a.Fingerprint {
		return errors.New("comparison report artifact fingerprint is invalid")
	}
	return nil
}

func (a ResearchComparisonReportArtifact) calculateFingerprint() (string, error) {
	payload := struct {
		SchemaVersion int                               `json:"schema_version"`
		Identity      ResearchComparisonIdentity        `json:"identity"`
		Cohort        ResearchComparisonCohort          `json:"cohort"`
		Sources       []ResearchComparisonMetricsSource `json:"sources"`
		Report        ResearchComparisonMetricsReport   `json:"report"`
	}{
		SchemaVersion: a.SchemaVersion,
		Identity: a.Identity,
		Cohort: a.Cohort,
		Sources: a.Sources,
		Report: a.Report,
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("encode comparison report artifact: %w", err)
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}

// ResearchComparisonReportArtifactSourceMetricsPolicy returns the metric policy
// required by the cohort identity. It is exposed for adapters that load source
// metrics and need to reject incompatible persisted result policies early.
func ResearchComparisonReportArtifactSourceMetricsPolicy(a ResearchComparisonReportArtifact) backtest.PerformancePolicy {
	return a.Identity.MetricPolicy
}
