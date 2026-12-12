package export

import (
	"testing"

	"github.com/Fatih918/crypto-tools/internal/jobs"
)

func TestParseExportJobRequiresExactSchemaAndPayload(t *testing.T) {
	valid := jobs.Job{
		ID: "d6c7d4f1-4f6e-4b82-9e1b-4f1d8c0a1234", JobType: XLSXExportJobType, SchemaVersion: XLSXExportJobSchema,
		Payload: map[string]any{"export_id": "a6c7d4f1-4f6e-4b82-9e1b-4f1d8c0a1234", "export_schema_version": float64(1)},
	}
	ref, err := parseExportJob(valid)
	if err != nil {
		t.Fatalf("parse valid export job: %v", err)
	}
	if ref.exportID != "a6c7d4f1-4f6e-4b82-9e1b-4f1d8c0a1234" || ref.version != 1 {
		t.Fatalf("unexpected export job reference: %+v", ref)
	}
}

func TestParseExportJobRejectsUnknownOrMalformedPayload(t *testing.T) {
	base := jobs.Job{
		ID: "d6c7d4f1-4f6e-4b82-9e1b-4f1d8c0a1234", JobType: XLSXExportJobType, SchemaVersion: XLSXExportJobSchema,
		Payload: map[string]any{"export_id": "a6c7d4f1-4f6e-4b82-9e1b-4f1d8c0a1234", "export_schema_version": float64(1)},
	}
	tests := map[string]func(*jobs.Job){
		"extra payload field":        func(job *jobs.Job) { job.Payload["path"] = "/tmp/evil.xlsx" },
		"non canonical export ID":    func(job *jobs.Job) { job.Payload["export_id"] = " a6c7d4f1-4f6e-4b82-9e1b-4f1d8c0a1234 " },
		"fractional version":         func(job *jobs.Job) { job.Payload["export_schema_version"] = float64(1.5) },
		"unsupported job schema":     func(job *jobs.Job) { job.SchemaVersion = "cip.backtest.export.xlsx.v2" },
		"unsupported export version": func(job *jobs.Job) { job.Payload["export_schema_version"] = float64(2) },
		"unsupported job type":       func(job *jobs.Job) { job.JobType = "backtest.export.other" },
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			job := base
			job.Payload = map[string]any{
				"export_id":             base.Payload["export_id"],
				"export_schema_version": base.Payload["export_schema_version"],
			}
			mutate(&job)
			if _, err := parseExportJob(job); err == nil {
				t.Fatal("expected malformed export job to be rejected")
			}
		})
	}
}

func TestExportIntegerPayloadRejectsUnsupportedTypes(t *testing.T) {
	for _, value := range []any{"1", true, nil, float64(1.25)} {
		if _, ok := exportIntegerPayload(value); ok {
			t.Fatalf("exportIntegerPayload(%v) unexpectedly succeeded", value)
		}
	}
}

func TestCanonicalExportUUIDRejectsPathAndGlobCharacters(t *testing.T) {
	for _, value := range []string{"../outside", "*", "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa*", "A6c7d4f1-4f6e-4b82-9e1b-4f1d8c0a1234"} {
		if isCanonicalExportUUID(value) {
			t.Fatalf("isCanonicalExportUUID(%q) unexpectedly succeeded", value)
		}
	}
}
