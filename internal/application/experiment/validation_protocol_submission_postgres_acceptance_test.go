package experiment

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
	domain "github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
)

func TestValidationProtocolSubmissionPostgresAcceptance(t *testing.T) {
	pool := openExperimentSubmissionDatabase(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	plan := validationDispatchPlan(t)
	experimentID := submissionUUID(t)
	createdAt := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	plans, err := database.NewExperimentRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := plans.Create(ctx, experimentID, plan, createdAt); err != nil {
		t.Fatalf("persist parent experiment: %v", err)
	}

	service, err := NewPostgresValidationProtocolSubmissionService(pool, jobs.DefaultMaxPendingJobs)
	if err != nil {
		t.Fatal(err)
	}
	protocolTemplate := validationDispatchProtocol(t, plan.BaseInput)
	request := ValidationProtocolCreateRequest{
		ExperimentID: experimentID, Development: protocolTemplate.Development,
		Validation: protocolTemplate.Validation, WalkForward: protocolTemplate.WalkForward,
		FinalTest: protocolTemplate.FinalTest,
	}
	protocol, created, err := service.CreateProtocol(ctx, request)
	if err != nil {
		t.Fatalf("create validation protocol from persisted plan: %v", err)
	}
	expectedBaseFingerprint, err := backtest.FingerprintBacktestInput(plan.BaseInput)
	if err != nil {
		t.Fatal(err)
	}
	if !created || protocol.BaseInputFingerprint != expectedBaseFingerprint {
		t.Fatalf("protocol was not created from immutable parent plan: created=%v fingerprint=%s want=%s", created, protocol.BaseInputFingerprint, expectedBaseFingerprint)
	}
	replayedProtocol, replayCreated, err := service.CreateProtocol(ctx, request)
	if err != nil || replayCreated || replayedProtocol.Fingerprint != protocol.Fingerprint {
		t.Fatalf("protocol replay=(created:%v,err:%v), want identical immutable record", replayCreated, err)
	}

	manifestRequest := ValidationManifestCreateRequest{
		ExperimentID: experimentID, ProtocolFingerprint: protocol.Fingerprint,
		Role: domain.ValidationRoleWalkForwardTest, WindowID: "wf-01",
	}
	manifest, manifestCreated, err := service.CreateManifest(ctx, manifestRequest)
	if err != nil || !manifestCreated {
		t.Fatalf("create derived validation manifest=(%+v,created:%v,err:%v)", manifest, manifestCreated, err)
	}
	replayedManifest, manifestReplayCreated, err := service.CreateManifest(ctx, manifestRequest)
	if err != nil || manifestReplayCreated || replayedManifest.Fingerprint != manifest.Fingerprint {
		t.Fatalf("manifest replay=(%+v,created:%v,err:%v)", replayedManifest, manifestReplayCreated, err)
	}

	submissionRequest := ValidationEvaluationSubmissionRequest{
		ExperimentID: experimentID, ProtocolFingerprint: protocol.Fingerprint,
		EvaluationID: manifest.EvaluationID, MaxAttempts: 4,
	}
	wrongProtocolRequest := submissionRequest
	wrongProtocolRequest.ProtocolFingerprint = strings.Repeat("f", 64)
	if _, err := service.SubmitEvaluation(ctx, wrongProtocolRequest); !errors.Is(err, ErrInvalidValidationDispatch) {
		t.Fatalf("cross-protocol evaluation submission error=%v, want ErrInvalidValidationDispatch", err)
	}
	first, err := service.SubmitEvaluation(ctx, submissionRequest)
	if err != nil {
		t.Fatalf("submit derived evaluation: %v", err)
	}
	if !first.Created || first.Manifest.Role != domain.ValidationRoleWalkForwardTest ||
		first.Manifest.WindowID != "wf-01" || first.Dispatch.Job.ID == "" ||
		first.Dispatch.Job.JobType != ValidationEvaluationExecuteJobType {
		t.Fatalf("invalid first evaluation submission: %+v", first)
	}
	if len(first.Dispatch.Job.Payload) != 3 {
		t.Fatalf("queue envelope contains more than immutable references: %+v", first.Dispatch.Job.Payload)
	}
	if _, exists := first.Dispatch.Job.Payload["range"]; exists {
		t.Fatal("queue envelope must not contain caller-controlled or derived M13 ranges")
	}

	validationRepository, err := database.NewExperimentValidationRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	persistedManifest, err := validationRepository.GetManifest(ctx, experimentID, first.Manifest.EvaluationID)
	if err != nil || persistedManifest.Fingerprint != first.Manifest.Fingerprint {
		t.Fatalf("integrity-verified manifest=(%+v,%v)", persistedManifest, err)
	}
	attempts, err := validationRepository.ListAttempts(ctx, experimentID, first.Manifest.EvaluationID)
	if err != nil || len(attempts) != 1 || attempts[0].JobID != first.Dispatch.Job.ID {
		t.Fatalf("durable accepted attempt history=(%+v,%v)", attempts, err)
	}

	replayed, err := service.SubmitEvaluation(ctx, submissionRequest)
	if err != nil || replayed.Created || replayed.Dispatch.Job.ID != first.Dispatch.Job.ID ||
		replayed.Manifest.EvaluationID != first.Manifest.EvaluationID {
		t.Fatalf("evaluation replay created duplicate work: first=%+v replay=%+v err=%v", first, replayed, err)
	}
	var queueJobs int
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM cip.compute_jobs WHERE job_type=$1 AND correlation_id=$2", ValidationEvaluationExecuteJobType, experimentID).Scan(&queueJobs); err != nil {
		t.Fatal(err)
	}
	if queueJobs != 1 {
		t.Fatalf("validation queue jobs=%d, want exactly one after idempotent replay", queueJobs)
	}
}

func TestValidationProtocolSubmissionRejectsUnknownExperiment(t *testing.T) {
	pool := openExperimentSubmissionDatabase(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	service, err := NewPostgresValidationProtocolSubmissionService(pool, jobs.DefaultMaxPendingJobs)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.CreateProtocol(ctx, ValidationProtocolCreateRequest{ExperimentID: submissionUUID(t)}); err == nil {
		t.Fatal("missing experiment must not create a validation protocol")
	}
}
