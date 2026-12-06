package database

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/intelligence"
)

func TestRiskAssessmentSnapshotSerializationIsDeterministic(t *testing.T) {
	generatedAt := time.Date(2026, 12, 6, 1, 2, 3, 123456789, time.FixedZone("UTC+7", 7*60*60))
	policy := snapshotTestPolicy()
	policy.Dimensions[0].RequiredMetrics = []string{"z_metric", "a_metric"}
	evidence := []intelligence.Evidence{
		{ID: "ev-z", Category: "contract", Metric: "z_metric", Status: intelligence.EvidenceMissing, Reason: "not supplied"},
		{ID: "ev-a", Category: "contract", Metric: "a_metric", Status: intelligence.EvidenceObserved, Value: "true", Source: "fixture", ObservedAt: generatedAt},
	}
	metrics := []intelligence.MetricAssessment{
		{Dimension: intelligence.DimensionContract, Metric: "z_metric", Status: intelligence.EvidenceMissing, Severity: intelligence.SeverityUnknown, EvidenceIDs: []string{"ev-z"}},
		{Dimension: intelligence.DimensionContract, Metric: "a_metric", Status: intelligence.EvidenceObserved, Severity: intelligence.SeverityLow, EvidenceIDs: []string{"ev-a"}},
	}

	first, err := buildRiskAssessmentSnapshot(RiskAssessmentSnapshotInput{
		ID: "snapshot-1", AssetID: "asset-1", GeneratedAt: generatedAt,
		Policy: policy, Evidence: evidence, Metrics: metrics,
	})
	if err != nil {
		t.Fatalf("build first snapshot: %v", err)
	}
	second, err := buildRiskAssessmentSnapshot(RiskAssessmentSnapshotInput{
		ID: "snapshot-1", AssetID: "asset-1", GeneratedAt: generatedAt,
		Policy: policy, Evidence: []intelligence.Evidence{evidence[1], evidence[0]},
		Metrics: []intelligence.MetricAssessment{metrics[1], metrics[0]},
	})
	if err != nil {
		t.Fatalf("build reordered snapshot: %v", err)
	}
	firstJSON, err := marshalRiskAssessmentSnapshot(first)
	if err != nil {
		t.Fatalf("marshal first snapshot: %v", err)
	}
	secondJSON, err := marshalRiskAssessmentSnapshot(second)
	if err != nil {
		t.Fatalf("marshal reordered snapshot: %v", err)
	}
	if !bytes.Equal(firstJSON, secondJSON) {
		t.Fatalf("equivalent inputs produced different JSON:\n%s\n%s", firstJSON, secondJSON)
	}
	if first.GeneratedAt.Location() != time.UTC || first.GeneratedAt.Nanosecond()%int(time.Microsecond) != 0 {
		t.Fatalf("generated_at was not normalized to UTC microsecond precision: %s", first.GeneratedAt)
	}
}

func TestUnmarshalRiskAssessmentSnapshotCanonicalizesJSONBRepresentation(t *testing.T) {
	payload := []byte(`{
		"evaluation": {"Status":"insufficient_data","PolicyVersion":"policy-v1"},
		"metric_assessments": [],
		"evidence": [],
		"policy": {
			"Version":"policy-v1",
			"Dimensions":[{"Dimension":"contract","WeightBPS":10000,"RequiredMetrics":["metric"],"MinimumCoverageBPS":10000}],
			"MinimumOverallCoverageBPS":10000,
			"SeverityPoints":{"Informational":0,"Low":1000,"Medium":3000,"High":6000,"Critical":10000},
			"UnavailableEvidence":{"Missing":"exclude_from_dimension_score","Stale":"exclude_from_dimension_score","Unsupported":"exclude_from_dimension_score","Conflicted":"exclude_from_dimension_score"}
		},
		"generated_at":"2026-12-06T00:00:00Z",
		"asset_id":"asset-1",
		"schema_version":1
	}`)
	snapshot, canonical, err := unmarshalRiskAssessmentSnapshot(payload)
	if err != nil {
		t.Fatalf("unmarshal JSONB representation: %v", err)
	}
	if snapshot.AssetID != "asset-1" {
		t.Fatalf("asset id = %q, want asset-1", snapshot.AssetID)
	}
	if !json.Valid(canonical) {
		t.Fatalf("canonical payload is invalid JSON: %s", canonical)
	}
	if bytes.Equal(payload, canonical) {
		t.Fatal("test fixture should differ from canonical serialization")
	}
}

func TestUnmarshalRiskAssessmentSnapshotRejectsUnknownFieldsAndVersions(t *testing.T) {
	base := []byte(`{"schema_version":1,"unknown_field":true}`)
	if _, _, err := unmarshalRiskAssessmentSnapshot(base); err == nil {
		t.Fatal("unknown snapshot field accepted")
	}

	unsupported := RiskAssessmentSnapshot{SchemaVersion: RiskAssessmentSnapshotSchemaVersion + 1}
	if _, err := marshalRiskAssessmentSnapshot(unsupported); !errors.Is(err, ErrUnsupportedRiskAssessmentSnapshotVersion) {
		t.Fatalf("marshal unsupported version error = %v", err)
	}
}

func TestVerifyRiskAssessmentSnapshotMetadataRejectsMismatch(t *testing.T) {
	snapshot := RiskAssessmentSnapshot{
		SchemaVersion: RiskAssessmentSnapshotSchemaVersion,
		AssetID:       "asset-1",
		GeneratedAt:   time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC),
		Policy:        intelligence.RiskAssessmentPolicy{Version: "policy-v1"},
		Evaluation: intelligence.RiskEvaluation{
			Status:             intelligence.AssessmentPartial,
			OverallCoverageBPS: 7500,
		},
	}
	err := verifyRiskAssessmentSnapshotMetadata(
		snapshot, "asset-2", "policy-v1", 1, "partial",
		snapshot.GeneratedAt, 7500, nil,
	)
	if err == nil {
		t.Fatal("asset metadata mismatch was accepted")
	}
}

func snapshotTestPolicy() intelligence.RiskAssessmentPolicy {
	return intelligence.RiskAssessmentPolicy{
		Version: "policy-v1",
		Dimensions: []intelligence.RiskDimensionPolicy{{
			Dimension:          intelligence.DimensionContract,
			WeightBPS:          10000,
			RequiredMetrics:    []string{"metric"},
			MinimumCoverageBPS: 5000,
		}},
		MinimumOverallCoverageBPS: 5000,
		SeverityPoints: intelligence.SeverityPoints{
			Informational: 0, Low: 2000, Medium: 4000, High: 7000, Critical: 10000,
		},
		UnavailableEvidence: intelligence.UnavailableEvidencePolicy{
			Missing:     intelligence.UnavailableExcludeFromDimensionScore,
			Stale:       intelligence.UnavailableExcludeFromDimensionScore,
			Unsupported: intelligence.UnavailableExcludeFromDimensionScore,
			Conflicted:  intelligence.UnavailableExcludeFromDimensionScore,
		},
	}
}
