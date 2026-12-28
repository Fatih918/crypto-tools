package experiment

import (
	"errors"
	"testing"
	"time"

	domain "github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/jobs"
)

func TestValidationEvaluationDispatchRequestValidation(t *testing.T) {
	valid := ValidationEvaluationDispatchRequest{
		ExperimentID: "123e4567-e89b-12d3-a456-426614174000",
		EvaluationID: "evaluation_example",
		CreatedAt:    time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC),
	}
	if err := validateValidationEvaluationDispatchRequest(valid); err != nil {
		t.Fatalf("valid request rejected: %v", err)
	}
	cases := []struct {
		name   string
		mutate func(*ValidationEvaluationDispatchRequest)
	}{
		{"noncanonical experiment ID", func(r *ValidationEvaluationDispatchRequest) { r.ExperimentID = " " + r.ExperimentID }},
		{"malformed experiment UUID", func(r *ValidationEvaluationDispatchRequest) { r.ExperimentID = "not-a-uuid" }},
		{"invalid evaluation ID", func(r *ValidationEvaluationDispatchRequest) { r.EvaluationID = "evaluation_ " }},
		{"missing timestamp", func(r *ValidationEvaluationDispatchRequest) { r.CreatedAt = time.Time{} }},
		{"non-UTC timestamp", func(r *ValidationEvaluationDispatchRequest) {
			r.CreatedAt = r.CreatedAt.In(time.FixedZone("offset", 3600))
		}},
		{"excessive queue attempts", func(r *ValidationEvaluationDispatchRequest) { r.MaxAttempts = 101 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			request := valid
			tc.mutate(&request)
			if err := validateValidationEvaluationDispatchRequest(request); !errors.Is(err, ErrInvalidValidationDispatch) {
				t.Fatalf("error=%v, want ErrInvalidValidationDispatch", err)
			}
		})
	}
}

func TestValidationEvaluationQueueBindingIsStrictAndReferenceOnly(t *testing.T) {
	job := jobs.Job{
		ID:             "123e4567-e89b-12d3-a456-426614174000",
		JobType:        ValidationEvaluationExecuteJobType,
		SchemaVersion:  ValidationEvaluationExecuteJobSchema,
		CorrelationID:  "123e4567-e89b-12d3-a456-426614174000",
		IdempotencyKey: validationEvaluationJobNamespace + "123e4567-e89b-12d3-a456-426614174000:evaluation_example:1",
		Payload: map[string]any{
			"experiment_id":           "123e4567-e89b-12d3-a456-426614174000",
			"evaluation_id":           "evaluation_example",
			"manifest_schema_version": float64(domain.ValidationEvaluationSchemaVersion),
		},
	}
	if !validValidationEvaluationQueueBinding(job, job.CorrelationID, "evaluation_example", 1) {
		t.Fatal("valid reference-only job binding rejected")
	}
	mutated := job
	mutated.Payload = map[string]any{
		"experiment_id": job.CorrelationID, "evaluation_id": "evaluation_example",
		"manifest_schema_version": float64(domain.ValidationEvaluationSchemaVersion),
		"range":                   "caller-controlled",
	}
	if validValidationEvaluationQueueBinding(mutated, job.CorrelationID, "evaluation_example", 1) {
		t.Fatal("queue payload with caller-supplied range must be rejected")
	}
	mutated = job
	mutated.IdempotencyKey += ":other"
	if validValidationEvaluationQueueBinding(mutated, job.CorrelationID, "evaluation_example", 1) {
		t.Fatal("queue payload with mismatched idempotency key must be rejected")
	}
}

func TestValidationQueueAdmissionFailureCodeIsStable(t *testing.T) {
	if got := validationQueueAdmissionErrorCode(jobs.ErrQueueFull); got != "queue_full" {
		t.Fatalf("queue full code=%q", got)
	}
	if got := validationQueueAdmissionErrorCode(jobs.ErrPayloadTooLarge); got != "queue_payload_too_large" {
		t.Fatalf("payload code=%q", got)
	}
	if got := validationQueueAdmissionErrorCode(errors.New("arbitrary database error")); got != "queue_admission_failed" {
		t.Fatalf("fallback code=%q", got)
	}
}
