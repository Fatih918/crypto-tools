package experiment

import (
	"testing"

	domain "github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/jobs"
)

func TestParseSensitivityCandidateJobRequiresExactReferenceEnvelope(t *testing.T) {
	valid := jobs.Job{
		ID:            "123e4567-e89b-12d3-a456-426614174000",
		JobType:       SensitivityCandidateExecuteJobType,
		SchemaVersion: SensitivityCandidateExecuteJobSchema,
		CorrelationID: "123e4567-e89b-12d3-a456-426614174001",
		Payload: map[string]any{
			"experiment_id":           "123e4567-e89b-12d3-a456-426614174001",
			"sensitivity_fingerprint": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			"candidate_id":            "sensitivity_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
			"manifest_schema_version": float64(domain.SensitivityCandidateExecutionManifestSchemaVersion),
		},
	}
	if _, err := parseSensitivityCandidateJob(valid); err != nil {
		t.Fatalf("valid candidate reference envelope rejected: %v", err)
	}
	mutated := valid
	mutated.Payload = map[string]any{
		"experiment_id":           valid.CorrelationID,
		"sensitivity_fingerprint": valid.Payload["sensitivity_fingerprint"],
		"candidate_id":            valid.Payload["candidate_id"],
		"manifest_schema_version": float64(domain.SensitivityCandidateExecutionManifestSchemaVersion),
		"input":                   map[string]any{"range": "caller-controlled"},
	}
	if _, err := parseSensitivityCandidateJob(mutated); err == nil {
		t.Fatal("queue payload containing caller-supplied M13 input was accepted")
	}
	mutated = valid
	mutated.CorrelationID = "different"
	if _, err := parseSensitivityCandidateJob(mutated); err == nil {
		t.Fatal("correlation ID mismatch was accepted")
	}
	mutated = valid
	mutated.Payload["manifest_schema_version"] = float64(99)
	if _, err := parseSensitivityCandidateJob(mutated); err == nil {
		t.Fatal("unsupported manifest schema version was accepted")
	}
}

func TestValidSensitivityCandidateQueueBindingRejectsConflictingPayload(t *testing.T) {
	const (
		experimentID = "123e4567-e89b-12d3-a456-426614174001"
		fingerprint  = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		candidateID  = "sensitivity_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	)
	job := jobs.Job{
		ID:             "123e4567-e89b-12d3-a456-426614174000",
		JobType:        SensitivityCandidateExecuteJobType,
		SchemaVersion:  SensitivityCandidateExecuteJobSchema,
		CorrelationID:  experimentID,
		IdempotencyKey: "sensitivity:candidate:" + experimentID + ":" + fingerprint + ":" + candidateID + ":1",
		Payload: map[string]any{
			"experiment_id":           experimentID,
			"sensitivity_fingerprint": fingerprint,
			"candidate_id":            candidateID,
			"manifest_schema_version": float64(domain.SensitivityCandidateExecutionManifestSchemaVersion),
		},
	}
	if !validSensitivityCandidateQueueBinding(job, experimentID, fingerprint, candidateID, 1) {
		t.Fatal("canonical reference-only queue binding rejected")
	}
	job.Payload["input"] = map[string]any{"range": "forbidden"}
	if validSensitivityCandidateQueueBinding(job, experimentID, fingerprint, candidateID, 1) {
		t.Fatal("queue binding accepted caller-controlled input")
	}
}
