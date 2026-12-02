package workerprotocol

import (
	"encoding/json"
	"testing"
	"time"
)

const (
	testJobID         = "f8e5c6e4-9e36-4d8c-9e6d-8f5fbc7d1b10"
	testCorrelationID = "4c0b8b3d-2f8a-4f1a-9c2b-5a6d8e7f9012"
)

func TestEncodeJobNormalizesTimestampAndValidatesContract(t *testing.T) {
	job := JobEnvelope{
		SchemaVersion: JobSchemaVersion,
		JobID:         testJobID,
		JobType:       "marketdata.normalize",
		CreatedAt:     time.Date(2026, 12, 2, 12, 0, 0, 0, time.FixedZone("UTC+2", 2*60*60)),
		CorrelationID: testCorrelationID,
		Payload:       map[string]any{"limit": 100},
	}
	encoded, err := EncodeJob(job)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded["created_at"] != "2026-12-02T10:00:00Z" {
		t.Fatalf("timestamp was not normalized to UTC: %v", decoded["created_at"])
	}
}

func TestEncodeJobRejectsInvalidEnvelope(t *testing.T) {
	job := JobEnvelope{
		SchemaVersion:  JobSchemaVersion,
		JobID:          "bad",
		JobType:        "Bad Type",
		CreatedAt:      time.Now(),
		CorrelationID:  testCorrelationID,
		Payload:        map[string]any{},
	}
	if _, err := EncodeJob(job); err == nil {
		t.Fatal("expected invalid envelope error")
	}
}

func TestDecodeResultValidatesJobBindingAndForwardFields(t *testing.T) {
	raw := []byte(`{"schema_version":"cip.result.v1","job_id":"f8e5c6e4-9e36-4d8c-9e6d-8f5fbc7d1b10","status":"succeeded","started_at":"2026-12-02T10:00:00Z","completed_at":"2026-12-02T10:00:01Z","worker_version":"0.1.0","output":{"rows":42},"future_metadata":{"trace":"abc"}}`)
	result, err := DecodeResult(raw, testJobID)
	if err != nil {
		t.Fatal(err)
	}
	if result.Output["rows"] != float64(42) {
		t.Fatalf("unexpected output: %#v", result.Output)
	}
	if _, err := DecodeResult(raw, testCorrelationID); err == nil {
		t.Fatal("expected mismatched job ID to be rejected")
	}
}

func TestDecodeResultRejectsFailedResultWithoutError(t *testing.T) {
	raw := []byte(`{"schema_version":"cip.result.v1","job_id":"f8e5c6e4-9e36-4d8c-9e6d-8f5fbc7d1b10","status":"failed","started_at":"2026-12-02T10:00:00Z","completed_at":"2026-12-02T10:00:01Z","worker_version":"0.1.0"}`)
	if _, err := DecodeResult(raw, testJobID); err == nil {
		t.Fatal("expected failed result without typed error to be rejected")
	}
}
