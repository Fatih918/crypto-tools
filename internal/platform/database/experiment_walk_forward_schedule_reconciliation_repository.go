package database

import (
	"context"
	"errors"

	"github.com/Fatih918/crypto-tools/internal/experiment"
)

// ErrWalkForwardScheduleReconciliationNotFound indicates that the canonical
// schedule identified by experiment and fingerprint does not exist.
var ErrWalkForwardScheduleReconciliationNotFound = ErrWalkForwardScheduleNotFound

// ExperimentWalkForwardScheduleReconciliationRepository exposes the verified
// schedule read model to read-only application and HTTP layers.
type ExperimentWalkForwardScheduleReconciliationRepository struct {
	db experimentDB
}

func NewExperimentWalkForwardScheduleReconciliationRepository(db experimentDB) (*ExperimentWalkForwardScheduleReconciliationRepository, error) {
	if db == nil {
		return nil, errors.New("PostgreSQL database is required")
	}
	return &ExperimentWalkForwardScheduleReconciliationRepository{db: db}, nil
}

// Get reconciles persisted immutable artifacts. It does not mutate state,
// enqueue work, rerun M13, or recalculate performance metrics.
func (r *ExperimentWalkForwardScheduleReconciliationRepository) Get(
	ctx context.Context, experimentID, scheduleFingerprint string,
) (experiment.WalkForwardScheduleReconciliation, error) {
	if r == nil || r.db == nil {
		return experiment.WalkForwardScheduleReconciliation{}, errors.New("walk-forward schedule reconciliation repository is not initialized")
	}
	return ReconcilePersistedWalkForwardSchedule(ctx, r.db, experimentID, scheduleFingerprint)
}
