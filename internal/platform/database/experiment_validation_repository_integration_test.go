package database

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
	"github.com/Fatih918/crypto-tools/internal/experiment"
)

func validationPersistenceFixture(t *testing.T, plan experiment.Plan) experiment.ValidationProtocol {
	t.Helper()
	source := plan.BaseInput.Range
	duration := source.End.Sub(source.Start)
	boundary := func(n int64) time.Time { return source.Start.Add(time.Duration(int64(duration) * n / 10)) }
	if !boundary(0).Before(boundary(1)) || !boundary(8).Before(boundary(10)) {
		t.Fatal("experiment range is too short for validation persistence fixture")
	}
	eval := func(start, end time.Time) backtest.EvaluationRange {
		return backtest.EvaluationRange{Start: start, End: end}
	}
	protocol, err := experiment.BuildValidationProtocol(
		plan.BaseInput,
		experiment.EvaluationWindow{ID: "development", Range: eval(boundary(0), boundary(1))},
		experiment.EvaluationWindow{ID: "validation", Range: eval(boundary(1), boundary(2))},
		[]experiment.WalkForwardEvaluationWindow{
			{ID: "wf-01", TrainingRange: eval(boundary(2), boundary(4)), ValidationRange: eval(boundary(4), boundary(5)), TestRange: eval(boundary(5), boundary(6))},
			{ID: "wf-02", TrainingRange: eval(boundary(2), boundary(6)), ValidationRange: eval(boundary(6), boundary(7)), TestRange: eval(boundary(7), boundary(8))},
		},
		experiment.EvaluationWindow{ID: "final_test", Range: eval(boundary(8), boundary(10))},
	)
	if err != nil {
		t.Fatalf("build validation protocol fixture: %v", err)
	}
	return protocol
}

func TestExperimentValidationRepositoryPostgresIntegration(t *testing.T) {
	databaseURL := os.Getenv("CIP_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("CIP_TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool, err := Open(ctx, PoolConfig{URL: databaseURL, MaxConns: 6, MinConns: 0, HealthTimeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("open integration database: %v", err)
	}
	defer pool.Close()
	if err := ApplyMigrations(ctx, pool); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}

	plan, _, _, _ := selectionRepositoryFixture(t)
	experimentID := integrationExperimentUUID(t)
	createdAt := time.Date(2026, 12, 27, 11, 0, 0, 0, time.UTC)
	plans, err := NewExperimentRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := plans.Create(ctx, experimentID, plan, createdAt); err != nil {
		t.Fatalf("persist parent experiment: %v", err)
	}

	protocol := validationPersistenceFixture(t, plan)
	repository, err := NewExperimentValidationRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	created, err := repository.StoreProtocol(ctx, experimentID, protocol, createdAt.Add(time.Minute))
	if err != nil || !created {
		t.Fatalf("first protocol store=(%v,%v), want (true,nil)", created, err)
	}
	created, err = repository.StoreProtocol(ctx, experimentID, protocol, createdAt.Add(2*time.Minute))
	if err != nil || created {
		t.Fatalf("protocol replay=(%v,%v), want (false,nil)", created, err)
	}
	loadedProtocol, err := repository.GetProtocol(ctx, experimentID, protocol.Fingerprint)
	if err != nil {
		t.Fatalf("integrity-read protocol: %v", err)
	}
	if loadedProtocol.Fingerprint != protocol.Fingerprint || len(loadedProtocol.WalkForward) != 2 {
		t.Fatal("loaded protocol differs from canonical protocol")
	}

	manifest, err := experiment.BuildValidationEvaluationManifest(loadedProtocol, experiment.ValidationRoleWalkForwardTest, "wf-01")
	if err != nil {
		t.Fatalf("build manifest: %v", err)
	}
	created, err = repository.StoreManifest(ctx, experimentID, protocol.Fingerprint, manifest, createdAt.Add(3*time.Minute))
	if err != nil || !created {
		t.Fatalf("first manifest store=(%v,%v), want (true,nil)", created, err)
	}
	created, err = repository.StoreManifest(ctx, experimentID, protocol.Fingerprint, manifest, createdAt.Add(4*time.Minute))
	if err != nil || created {
		t.Fatalf("manifest replay=(%v,%v), want (false,nil)", created, err)
	}
	loadedManifest, err := repository.GetManifest(ctx, experimentID, manifest.EvaluationID)
	if err != nil {
		t.Fatalf("integrity-read manifest: %v", err)
	}
	if loadedManifest.Fingerprint != manifest.Fingerprint || loadedManifest.InputFingerprint != manifest.InputFingerprint {
		t.Fatal("loaded manifest differs from canonical manifest")
	}

	failed, err := experiment.BuildValidationEvaluationAttempt(manifest.EvaluationID, 1, experiment.ValidationAttemptFailed, createdAt.Add(5*time.Minute), "worker_unavailable")
	if err != nil {
		t.Fatal(err)
	}
	created, err = repository.RecordAttempt(ctx, experimentID, manifest.EvaluationID, failed)
	if err != nil || !created {
		t.Fatalf("first failed attempt=(%v,%v), want (true,nil)", created, err)
	}
	created, err = repository.RecordAttempt(ctx, experimentID, manifest.EvaluationID, failed)
	if err != nil || created {
		t.Fatalf("attempt replay=(%v,%v), want (false,nil)", created, err)
	}
	conflicting, err := experiment.BuildValidationEvaluationAttempt(manifest.EvaluationID, 1, experiment.ValidationAttemptCancelled, createdAt.Add(5*time.Minute), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repository.RecordAttempt(ctx, experimentID, manifest.EvaluationID, conflicting); !errors.Is(err, ErrValidationRecordConflict) {
		t.Fatalf("conflicting attempt error=%v, want ErrValidationRecordConflict", err)
	}
	skipped, err := experiment.BuildValidationEvaluationAttempt(manifest.EvaluationID, 3, experiment.ValidationAttemptAccepted, createdAt.Add(7*time.Minute), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repository.RecordAttempt(ctx, experimentID, manifest.EvaluationID, skipped); !errors.Is(err, ErrValidationAttemptSequence) {
		t.Fatalf("attempt sequence error=%v, want ErrValidationAttemptSequence", err)
	}
	accepted, err := experiment.BuildValidationEvaluationAttempt(manifest.EvaluationID, 2, experiment.ValidationAttemptAccepted, createdAt.Add(6*time.Minute), "")
	if err != nil {
		t.Fatal(err)
	}
	created, err = repository.RecordAttempt(ctx, experimentID, manifest.EvaluationID, accepted)
	if err != nil || !created {
		t.Fatalf("second attempt=(%v,%v), want (true,nil)", created, err)
	}
	history, err := repository.ListAttempts(ctx, experimentID, manifest.EvaluationID)
	if err != nil {
		t.Fatalf("integrity-read attempt history: %v", err)
	}
	cancelled, err := experiment.BuildValidationEvaluationAttempt(manifest.EvaluationID, 3, experiment.ValidationAttemptCancelled, createdAt.Add(7*time.Minute), "")
	if err != nil {
		t.Fatal(err)
	}
	created, err = repository.RecordAttempt(ctx, experimentID, manifest.EvaluationID, cancelled)
	if err != nil || !created {
		t.Fatalf("third cancelled attempt=(%v,%v), want (true,nil)", created, err)
	}
	history, err = repository.ListAttempts(ctx, experimentID, manifest.EvaluationID)
	if err != nil {
		t.Fatalf("read complete attempt history: %v", err)
	}
	if len(history) != 3 || history[0].Outcome != experiment.ValidationAttemptFailed ||
		history[1].Outcome != experiment.ValidationAttemptAccepted || history[2].Outcome != experiment.ValidationAttemptCancelled {
		t.Fatalf("attempt history does not preserve all ordered outcomes: %+v", history)
	}
	if _, err := repository.GetManifest(ctx, experimentID, "evaluation_missing"); !errors.Is(err, ErrValidationManifestNotFound) {
		t.Fatalf("missing manifest error=%v", err)
	}
	// Simulate privileged out-of-band payload corruption; the repository must
	// detect it even when an administrator bypasses the append-only trigger.
	manifestCorruptionTx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin manifest corruption fixture: %v", err)
	}
	if _, err := manifestCorruptionTx.Exec(ctx, `ALTER TABLE cip.experiment_validation_evaluation_manifests DISABLE TRIGGER experiment_validation_manifests_immutable`); err != nil {
		_ = manifestCorruptionTx.Rollback(context.Background())
		t.Fatalf("disable manifest trigger: %v", err)
	}
	if _, err := manifestCorruptionTx.Exec(ctx, `UPDATE cip.experiment_validation_evaluation_manifests
        SET manifest_payload=jsonb_set(manifest_payload,'{window_id}','"tampered"')
        WHERE experiment_id=$1 AND evaluation_id=$2`, experimentID, manifest.EvaluationID); err != nil {
		_ = manifestCorruptionTx.Rollback(context.Background())
		t.Fatalf("tamper manifest payload: %v", err)
	}
	if _, err := manifestCorruptionTx.Exec(ctx, `ALTER TABLE cip.experiment_validation_evaluation_manifests ENABLE TRIGGER experiment_validation_manifests_immutable`); err != nil {
		_ = manifestCorruptionTx.Rollback(context.Background())
		t.Fatalf("restore manifest immutability trigger: %v", err)
	}
	if err := manifestCorruptionTx.Commit(ctx); err != nil {
		t.Fatalf("commit manifest corruption: %v", err)
	}
	if _, err := repository.GetManifest(ctx, experimentID, manifest.EvaluationID); !errors.Is(err, ErrInvalidValidationRecord) {
		t.Fatalf("tampered manifest read error=%v, want ErrInvalidValidationRecord", err)
	}
	protocolCorruptionTx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin protocol corruption fixture: %v", err)
	}
	if _, err := protocolCorruptionTx.Exec(ctx, `ALTER TABLE cip.experiment_validation_protocols DISABLE TRIGGER experiment_validation_protocols_immutable`); err != nil {
		_ = protocolCorruptionTx.Rollback(context.Background())
		t.Fatalf("disable protocol trigger: %v", err)
	}
	if _, err := protocolCorruptionTx.Exec(ctx, `UPDATE cip.experiment_validation_protocols
        SET protocol_payload=jsonb_set(protocol_payload,'{version}','"tampered"')
        WHERE experiment_id=$1 AND protocol_fingerprint=$2`, experimentID, protocol.Fingerprint); err != nil {
		_ = protocolCorruptionTx.Rollback(context.Background())
		t.Fatalf("tamper protocol payload: %v", err)
	}
	if _, err := protocolCorruptionTx.Exec(ctx, `ALTER TABLE cip.experiment_validation_protocols ENABLE TRIGGER experiment_validation_protocols_immutable`); err != nil {
		_ = protocolCorruptionTx.Rollback(context.Background())
		t.Fatalf("restore protocol immutability trigger: %v", err)
	}
	if err := protocolCorruptionTx.Commit(ctx); err != nil {
		t.Fatalf("commit protocol corruption: %v", err)
	}
	if _, err := repository.GetProtocol(ctx, experimentID, protocol.Fingerprint); !errors.Is(err, ErrInvalidValidationRecord) {
		t.Fatalf("tampered protocol read error=%v, want ErrInvalidValidationRecord", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE cip.experiment_validation_protocols SET created_at=$1
        WHERE experiment_id=$2 AND protocol_fingerprint=$3`, createdAt.Add(8*time.Minute), experimentID, protocol.Fingerprint); err == nil {
		t.Fatal("immutable validation protocol accepted UPDATE")
	}
	if _, err := pool.Exec(ctx, `DELETE FROM cip.experiment_validation_evaluation_attempts
        WHERE experiment_id=$1 AND evaluation_id=$2`, experimentID, manifest.EvaluationID); err == nil {
		t.Fatal("append-only validation attempt history accepted DELETE")
	}
}
