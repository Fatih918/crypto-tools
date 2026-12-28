package main

import (
	"github.com/Fatih918/crypto-tools/internal/application/backtest"
	appExperiment "github.com/Fatih918/crypto-tools/internal/application/experiment"
	backtestExport "github.com/Fatih918/crypto-tools/internal/application/export"
	"github.com/Fatih918/crypto-tools/internal/workersupervisor"
)

func buildManagedJobHandlers(
	backtestHandler workersupervisor.ManagedJobHandler,
	experimentHandler workersupervisor.ManagedJobHandler,
	partitionHandler workersupervisor.ManagedJobHandler,
	finalTestHandler workersupervisor.ManagedJobHandler,
	walkForwardWindowTestHandler workersupervisor.ManagedJobHandler,
	validationEvaluationHandler workersupervisor.ManagedJobHandler,
	sensitivityCandidateHandler workersupervisor.ManagedJobHandler,
	exportHandler workersupervisor.ManagedJobHandler,
) map[string]workersupervisor.ManagedJobHandler {
	return map[string]workersupervisor.ManagedJobHandler{
		backtest.BacktestExecuteJobType:                   backtestHandler,
		appExperiment.TrialExecuteJobType:                 experimentHandler,
		appExperiment.PartitionExecuteJobType:             partitionHandler,
		appExperiment.TestPartitionExecuteJobType:         finalTestHandler,
		appExperiment.WalkForwardWindowTestExecuteJobType: walkForwardWindowTestHandler,
		appExperiment.ValidationEvaluationExecuteJobType:  validationEvaluationHandler,
		appExperiment.SensitivityCandidateExecuteJobType:  sensitivityCandidateHandler,
		backtestExport.XLSXExportJobType:                  exportHandler,
	}
}
