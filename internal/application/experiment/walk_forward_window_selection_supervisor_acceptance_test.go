package experiment

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	domainExperiment "github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/workerprotocol"
	"github.com/Fatih918/crypto-tools/internal/workersupervisor"
)

const walkForwardSelectionPreflightJobType = "experiment.walk_forward.selection_preflight"

type walkForwardSelectionSupervisorQueue struct {
	job               jobs.Job
	claimed           bool
	status            string
	attempts          int
	completeCalls     int
	failCalls         int
	cancellationCalls int
}

func (r *walkForwardSelectionSupervisorQueue) Claim(context.Context, jobs.ClaimOptions) (jobs.Job, error) {
	if r.claimed {
		return jobs.Job{}, jobs.ErrNotFound
	}
	r.claimed = true
	r.status = "running"
	r.attempts++
	return r.job, nil
}

func (*walkForwardSelectionSupervisorQueue) Heartbeat(context.Context, string, string, time.Duration) (bool, error) {
	return false, nil
}

func (r *walkForwardSelectionSupervisorQueue) Complete(context.Context, string, string, map[string]any) error {
	r.completeCalls++
	r.status = "succeeded"
	return nil
}

func (r *walkForwardSelectionSupervisorQueue) Fail(context.Context, string, string, jobs.JobError, time.Duration) error {
	r.failCalls++
	r.status = "failed"
	return nil
}

func (r *walkForwardSelectionSupervisorQueue) AcknowledgeCancellation(context.Context, string, string) error {
	r.cancellationCalls++
	r.status = "cancelled"
	return nil
}

type walkForwardSelectionSupervisorHandler struct {
	preflight         *WalkForwardWindowSelectionPreflight
	executeCalls      int
	successCalls      int
	failureCalls      int
	cancellationCalls int
}

func (h *walkForwardSelectionSupervisorHandler) Start(ctx context.Context, job jobs.Job, _ string) error {
	experimentID, _ := job.Payload["experiment_id"].(string)
	scheduleFingerprint, _ := job.Payload["schedule_fingerprint"].(string)
	windowID, _ := job.Payload["window_id"].(string)
	_, err := h.preflight.Load(ctx, experimentID, scheduleFingerprint, windowID)
	return err
}

func (h *walkForwardSelectionSupervisorHandler) Execute(context.Context, jobs.Job) (any, error) {
	h.executeCalls++
	return nil, nil
}

func (h *walkForwardSelectionSupervisorHandler) FinalizeSuccess(context.Context, jobs.Job, string, any) error {
	h.successCalls++
	return nil
}

func (h *walkForwardSelectionSupervisorHandler) FinalizeFailure(context.Context, jobs.Job, string, jobs.JobError, time.Duration) (string, error) {
	h.failureCalls++
	return "failed", nil
}

func (h *walkForwardSelectionSupervisorHandler) FinalizeCancellation(context.Context, jobs.Job, string) error {
	h.cancellationCalls++
	return nil
}

type walkForwardSelectionSupervisorUnusedExecutor struct{}

func (walkForwardSelectionSupervisorUnusedExecutor) Execute(context.Context, workerprotocol.JobEnvelope) (workerprotocol.JobResult, error) {
	return workerprotocol.JobResult{}, errors.New("generic executor must not run for a managed preflight job")
}

func TestWalkForwardSelectionPreflightSupervisorStopsBeforeExecutionAndFinalization(t *testing.T) {
	scheduleFingerprint := strings.Repeat("a", 64)
	requestedWindowID := strings.Repeat("b", 64)

	tests := []struct {
		name     string
		artifact domainExperiment.WalkForwardWindowSelection
		readErr  error
		wantErr  error
	}{
		{
			name: "cross-window artifact",
			artifact: domainExperiment.WalkForwardWindowSelection{
				ScheduleFingerprint: scheduleFingerprint,
				WindowID:            strings.Repeat("c", 64),
			},
			wantErr: ErrInvalidWalkForwardWindowSelectionReference,
		},
		{
			name:    "persisted evidence integrity failure",
			readErr: errors.New("persisted selection evidence failed integrity validation"),
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			preflight, err := NewWalkForwardWindowSelectionPreflight(walkForwardWindowSelectionReaderStub{
				artifact: test.artifact,
				err:      test.readErr,
			})
			if err != nil {
				t.Fatal(err)
			}

			job := jobs.Job{
				ID:            "7a2f6f0a-8e5b-4c4b-a31d-9db4f5d5a7c1",
				JobType:       walkForwardSelectionPreflightJobType,
				SchemaVersion: "cip.experiment.walk_forward.selection_preflight.v1",
				CreatedAt:     time.Now().UTC(),
				CorrelationID: "4c0b8b3d-2f8a-4f1a-9c2b-5a6d8e7f9012",
				Payload: map[string]any{
					"experiment_id":        "experiment-acceptance",
					"schedule_fingerprint": scheduleFingerprint,
					"window_id":            requestedWindowID,
				},
			}
			queue := &walkForwardSelectionSupervisorQueue{job: job, status: "queued"}
			handler := &walkForwardSelectionSupervisorHandler{preflight: preflight}
			supervisor, err := workersupervisor.New(queue, walkForwardSelectionSupervisorUnusedExecutor{}, workersupervisor.Config{
				WorkerID:          "walk-forward-preflight-acceptance",
				LeaseDuration:     5 * time.Second,
				HeartbeatInterval: 100 * time.Millisecond,
				PollInterval:      10 * time.Millisecond,
				ManagedHandlers: map[string]workersupervisor.ManagedJobHandler{
					walkForwardSelectionPreflightJobType: handler,
				},
			})
			if err != nil {
				t.Fatal(err)
			}

			err = supervisor.Run(context.Background())
			if err == nil {
				t.Fatal("supervisor accepted a rejected walk-forward selection preflight")
			}
			if test.wantErr != nil && !errors.Is(err, test.wantErr) {
				t.Fatalf("supervisor error = %v, want %v", err, test.wantErr)
			}
			if test.readErr != nil && !strings.Contains(err.Error(), test.readErr.Error()) {
				t.Fatalf("supervisor error = %v, want persisted integrity failure %q", err, test.readErr)
			}

			if handler.executeCalls != 0 || handler.successCalls != 0 ||
				handler.failureCalls != 0 || handler.cancellationCalls != 0 {
				t.Fatalf("preflight rejection reached downstream execution/finalization: %+v", handler)
			}
			if queue.status != "running" || queue.attempts != 1 ||
				queue.completeCalls != 0 || queue.failCalls != 0 || queue.cancellationCalls != 0 {
				t.Fatalf("preflight rejection unexpectedly finalized queue state: %+v", queue)
			}
		})
	}
}
