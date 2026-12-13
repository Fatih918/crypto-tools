package experiment

import (
	"errors"

	"github.com/jackc/pgx/v5/pgxpool"
)

// NewPostgresManagedHandler composes the production PostgreSQL trial lifecycle
// services around the existing M13 execution pipeline. The worker and the
// PostgreSQL acceptance tests use this same factory so dependency wiring cannot
// drift between production registration and the verified lifecycle path.
func NewPostgresManagedHandler(pool *pgxpool.Pool, pipeline trialExecutionPipeline) (*ManagedHandler, error) {
	if pool == nil {
		return nil, errors.New("PostgreSQL pool is required")
	}
	if pipeline == nil {
		return nil, errors.New("M13 execution pipeline is required")
	}
	start, err := NewTrialStartService(pool)
	if err != nil {
		return nil, err
	}
	finalization, err := NewTrialFinalizationService(pool)
	if err != nil {
		return nil, err
	}
	return NewManagedHandler(pipeline, start, finalization, finalization)
}
