package database

import (
	"crypto/sha256"
	"testing"
)

func TestLoadMigrations(t *testing.T) {
	migrations, err := loadMigrations()
	if err != nil {
		t.Fatalf("loadMigrations() error = %v", err)
	}
	if len(migrations) != 37 {
		t.Fatalf("got %d migrations, want 37", len(migrations))
	}

	want := []struct {
		version  int64
		name     string
		filename string
	}{
		{version: 1, name: "create_platform_schema", filename: "000001_create_platform_schema.up.sql"},
		{version: 2, name: "create_market_data_schema", filename: "000002_create_market_data_schema.up.sql"},
		{version: 3, name: "create_compute_jobs", filename: "000003_create_compute_jobs.up.sql"},
		{version: 4, name: "market_candle_revision_history", filename: "000004_market_candle_revision_history.up.sql"},
		{version: 5, name: "create_risk_assessment_snapshots", filename: "000005_create_risk_assessment_snapshots.up.sql"},
		{version: 6, name: "create_backtest_run_records", filename: "000006_create_backtest_run_records.up.sql"},
		{version: 7, name: "create_backtest_run_results", filename: "000007_create_backtest_run_results.up.sql"},
		{version: 8, name: "create_backtest_exports", filename: "000008_create_backtest_exports.up.sql"},
		{version: 9, name: "create_experiments", filename: "000009_create_experiments.up.sql"},
		{version: 10, name: "create_experiment_submission_keys", filename: "000010_create_experiment_submission_keys.up.sql"},
		{version: 11, name: "create_experiment_selection_artifacts", filename: "000011_create_experiment_selection_artifacts.up.sql"},
		{version: 12, name: "create_experiment_partition_executions", filename: "000012_create_experiment_partition_executions.up.sql"},
		{version: 13, name: "create_experiment_partition_execution_events", filename: "000013_create_experiment_partition_execution_events.up.sql"},
		{version: 14, name: "create_experiment_partition_sample_evidence", filename: "000014_create_experiment_partition_sample_evidence.up.sql"},
		{version: 15, name: "allow_zero_partition_sample_evidence", filename: "000015_allow_zero_partition_sample_evidence.up.sql"},
		{version: 16, name: "create_partition_evidence_assembly_outbox", filename: "000016_create_partition_evidence_assembly_outbox.up.sql"},
		{version: 17, name: "add_partition_evidence_claim_token", filename: "000017_add_partition_evidence_claim_token.up.sql"},
		{version: 18, name: "create_experiment_test_partition_executions", filename: "000018_create_experiment_test_partition_executions.up.sql"},
		{version: 19, name: "create_experiment_test_partition_execution_events", filename: "000019_create_experiment_test_partition_execution_events.up.sql"},
		{version: 20, name: "create_experiment_test_partition_evidence_artifacts", filename: "000020_create_experiment_test_partition_evidence_artifacts.up.sql"},
		{version: 21, name: "create_experiment_walk_forward_schedules", filename: "000021_create_experiment_walk_forward_schedules.up.sql"},
		{version: 22, name: "create_experiment_walk_forward_window_selections", filename: "000022_create_experiment_walk_forward_window_selections.up.sql"},
		{version: 23, name: "create_experiment_walk_forward_window_test_executions", filename: "000023_create_experiment_walk_forward_window_test_executions.up.sql"},
		{version: 24, name: "create_experiment_walk_forward_window_test_execution_events", filename: "000024_create_experiment_walk_forward_window_test_execution_events.up.sql"},
		{version: 25, name: "create_experiment_walk_forward_window_test_evidence", filename: "000025_create_experiment_walk_forward_window_test_evidence.up.sql"},
		{version: 26, name: "create_experiment_research_comparison_reports", filename: "000026_create_experiment_research_comparison_reports.up.sql"},
		{version: 27, name: "create_experiment_validation_protocol_records", filename: "000027_create_experiment_validation_protocol_records.up.sql"},
		{version: 28, name: "bind_validation_attempts_to_queue_jobs", filename: "000028_bind_validation_attempts_to_queue_jobs.up.sql"},
		{version: 29, name: "create_experiment_validation_execution_lifecycle", filename: "000029_create_experiment_validation_execution_lifecycle.up.sql"},
		{version: 30, name: "create_experiment_parameter_sensitivity_plans", filename: "000030_create_experiment_parameter_sensitivity_plans.up.sql"},
		{version: 31, name: "create_experiment_parameter_sensitivity_execution_lifecycle", filename: "000031_create_experiment_parameter_sensitivity_execution_lifecycle.up.sql"},
		{version: 32, name: "create_experiment_parameter_sensitivity_sample_evidence", filename: "000032_create_experiment_parameter_sensitivity_sample_evidence.up.sql"},
		{version: 33, name: "create_experiment_market_regime_artifacts", filename: "000033_create_experiment_market_regime_artifacts.up.sql"},
		{version: 34, name: "create_experiment_validation_reports", filename: "000034_create_experiment_validation_reports.up.sql"},
		{version: 35, name: "create_experiment_validation_uncertainty_artifacts", filename: "000035_create_experiment_validation_uncertainty_artifacts.up.sql"},
		{version: 36, name: "create_experiment_execution_stress_evidence", filename: "000036_create_experiment_execution_stress_evidence.up.sql"},
		{version: 37, name: "create_experiment_parameter_interaction_plans", filename: "000037_create_experiment_parameter_interaction_plans.up.sql"},
	}
	for i, expected := range want {
		got := migrations[i]
		if got.version != expected.version || got.name != expected.name || got.filename != expected.filename {
			t.Errorf("migration %d metadata = (%d, %q, %q), want (%d, %q, %q)",
				i, got.version, got.name, got.filename, expected.version, expected.name, expected.filename)
		}
		if got.checksum != sha256.Sum256(got.contents) {
			t.Errorf("migration %d checksum does not match embedded contents", i)
		}
		if len(got.contents) == 0 {
			t.Errorf("migration %d SQL must not be empty", i)
		}
	}
}
