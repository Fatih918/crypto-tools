package main

import (
	"context"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/application/backtest"
	appExperiment "github.com/Fatih918/crypto-tools/internal/application/experiment"
	backtestExport "github.com/Fatih918/crypto-tools/internal/application/export"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/workersupervisor"
)

type registrationTestHandler struct{ name string }

func (*registrationTestHandler) Start(context.Context, jobs.Job, string) error  { return nil }
func (*registrationTestHandler) Execute(context.Context, jobs.Job) (any, error) { return nil, nil }
func (*registrationTestHandler) FinalizeSuccess(context.Context, jobs.Job, string, any) error {
	return nil
}
func (*registrationTestHandler) FinalizeFailure(context.Context, jobs.Job, string, jobs.JobError, time.Duration) (string, error) {
	return "failed", nil
}
func (*registrationTestHandler) FinalizeCancellation(context.Context, jobs.Job, string) error {
	return nil
}

func TestBuildManagedJobHandlersRegistersEveryDomainHandler(t *testing.T) {
	backtestHandler := &registrationTestHandler{name: "backtest"}
	experimentHandler := &registrationTestHandler{name: "experiment"}
	partitionHandler := &registrationTestHandler{name: "partition"}
	finalTestHandler := &registrationTestHandler{name: "final-test"}
	walkForwardWindowTestHandler := &registrationTestHandler{name: "walk-forward-window-test"}
	validationEvaluationHandler := &registrationTestHandler{name: "validation-evaluation"}
	sensitivityCandidateHandler := &registrationTestHandler{name: "sensitivity-candidate"}
	exportHandler := &registrationTestHandler{name: "export"}

	handlers := buildManagedJobHandlers(
		backtestHandler, experimentHandler, partitionHandler, finalTestHandler, walkForwardWindowTestHandler, validationEvaluationHandler, sensitivityCandidateHandler, exportHandler,
	)
	expected := map[string]workersupervisor.ManagedJobHandler{
		backtest.BacktestExecuteJobType:                   backtestHandler,
		appExperiment.TrialExecuteJobType:                 experimentHandler,
		appExperiment.PartitionExecuteJobType:             partitionHandler,
		appExperiment.TestPartitionExecuteJobType:         finalTestHandler,
		appExperiment.WalkForwardWindowTestExecuteJobType: walkForwardWindowTestHandler,
		appExperiment.ValidationEvaluationExecuteJobType:  validationEvaluationHandler,
		appExperiment.SensitivityCandidateExecuteJobType:  sensitivityCandidateHandler,
		backtestExport.XLSXExportJobType:                  exportHandler,
	}
	if len(handlers) != len(expected) {
		t.Fatalf("registered managed handler count = %d, want %d", len(handlers), len(expected))
	}
	for jobType, want := range expected {
		got, ok := handlers[jobType]
		if !ok {
			t.Fatalf("job type %q is not registered", jobType)
		}
		if got != want {
			t.Fatalf("job type %q is registered to %T, want %T", jobType, got, want)
		}
	}
}
