package database

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/jackc/pgx/v5"
)

var (
	ErrWalkForwardScheduleNotFound = errors.New("walk-forward schedule not found")
	ErrWalkForwardScheduleConflict = errors.New("walk-forward schedule conflicts with persisted record")
)

type ExperimentWalkForwardScheduleRepository struct{ db experimentDB }

func NewExperimentWalkForwardScheduleRepository(db experimentDB) (*ExperimentWalkForwardScheduleRepository, error) {
	if db == nil {
		return nil, errors.New("PostgreSQL database is required")
	}
	return &ExperimentWalkForwardScheduleRepository{db: db}, nil
}

// Store persists a verified schedule and all complete windows atomically.
// Repeating an identical write is idempotent; a conflicting payload cannot
// replace an existing immutable schedule.
func (r *ExperimentWalkForwardScheduleRepository) Store(
	ctx context.Context,
	experimentID string,
	schedule experiment.WalkForwardSchedule,
	createdAt time.Time,
) (bool, error) {
	if r == nil || r.db == nil {
		return false, errors.New("walk-forward schedule repository is not initialized")
	}
	if strings.TrimSpace(experimentID) != experimentID || experimentID == "" ||
		createdAt.IsZero() || createdAt.Location() != time.UTC {
		return false, fmt.Errorf("%w: canonical experiment UUID and explicit UTC timestamp are required", ErrInvalidExperimentRecord)
	}
	if err := experiment.ValidateWalkForwardSchedule(schedule); err != nil {
		return false, fmt.Errorf("%w: invalid walk-forward schedule: %v", ErrInvalidExperimentRecord, err)
	}
	payload, err := json.Marshal(schedule)
	if err != nil {
		return false, fmt.Errorf("serialize walk-forward schedule: %w", err)
	}

	tx, err := r.db.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("begin walk-forward schedule persistence: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	var datasetFingerprint string
	err = tx.QueryRow(ctx, `SELECT dataset_fingerprint FROM cip.experiments
		WHERE experiment_id=$1 FOR SHARE`, experimentID).Scan(&datasetFingerprint)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrExperimentNotFound
	}
	if err != nil {
		return false, fmt.Errorf("load parent experiment for walk-forward schedule: %w", err)
	}
	if datasetFingerprint != schedule.Identity.DatasetFingerprint {
		return false, fmt.Errorf("%w: schedule dataset fingerprint differs from parent experiment", ErrInvalidExperimentRecord)
	}

	tag, err := tx.Exec(ctx, `INSERT INTO cip.experiment_walk_forward_schedules
		(experiment_id, schedule_fingerprint, schedule_schema_version, dataset_fingerprint,
		 window_count, skipped_window_count, schedule_payload, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7::jsonb,$8)
		ON CONFLICT DO NOTHING`,
		experimentID, schedule.Fingerprint, schedule.SchemaVersion, schedule.Identity.DatasetFingerprint,
		len(schedule.Windows), len(schedule.Skipped), string(payload), createdAt)
	if err != nil {
		return false, fmt.Errorf("insert immutable walk-forward schedule: %w", err)
	}
	if tag.RowsAffected() == 0 {
		var existingPayload string
		err := tx.QueryRow(ctx, `SELECT schedule_payload::text
			FROM cip.experiment_walk_forward_schedules
			WHERE experiment_id=$1 AND schedule_fingerprint=$2
			FOR SHARE`, experimentID, schedule.Fingerprint).Scan(&existingPayload)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, ErrWalkForwardScheduleConflict
		}
		if err != nil {
			return false, fmt.Errorf("read existing walk-forward schedule: %w", err)
		}
		var existing experiment.WalkForwardSchedule
		if err := json.Unmarshal([]byte(existingPayload), &existing); err != nil {
			return false, fmt.Errorf("%w: decode existing walk-forward schedule: %v", ErrInvalidExperimentRecord, err)
		}
		if err := experiment.ValidateWalkForwardSchedule(existing); err != nil {
			return false, fmt.Errorf("%w: existing walk-forward schedule failed integrity validation: %v", ErrInvalidExperimentRecord, err)
		}
		if existing.Fingerprint != schedule.Fingerprint {
			return false, ErrWalkForwardScheduleConflict
		}
		if err := r.validatePersistedWindows(ctx, tx, experimentID, schedule); err != nil {
			return false, err
		}
		if err := tx.Commit(ctx); err != nil {
			return false, fmt.Errorf("commit idempotent walk-forward schedule read: %w", err)
		}
		return false, nil
	}

	for _, window := range schedule.Windows {
		windowPayload, err := json.Marshal(window)
		if err != nil {
			return false, fmt.Errorf("serialize walk-forward window %d: %w", window.Index, err)
		}
		testRange := window.LeakageSafeSplit.Partitions[2].UsableRange
		if _, err := tx.Exec(ctx, `INSERT INTO cip.experiment_walk_forward_windows
			(experiment_id, schedule_fingerprint, window_id, window_index,
			 window_start, window_end, test_start, test_end, window_payload, created_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9::jsonb,$10)`,
			experimentID, schedule.Fingerprint, window.ID, window.Index,
			window.Range.Start, window.Range.End, testRange.Start, testRange.End,
			string(windowPayload), createdAt); err != nil {
			return false, fmt.Errorf("insert immutable walk-forward window %d: %w", window.Index, err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("commit walk-forward schedule: %w", err)
	}
	return true, nil
}

// Get loads a schedule and verifies both its canonical fingerprint and its
// normalized window rows before returning it to an execution workflow.
func (r *ExperimentWalkForwardScheduleRepository) Get(
	ctx context.Context,
	experimentID, scheduleFingerprint string,
) (experiment.WalkForwardSchedule, error) {
	if r == nil || r.db == nil {
		return experiment.WalkForwardSchedule{}, errors.New("walk-forward schedule repository is not initialized")
	}
	if strings.TrimSpace(experimentID) != experimentID || experimentID == "" ||
		!isLowercaseSHA256(scheduleFingerprint) {
		return experiment.WalkForwardSchedule{}, fmt.Errorf("%w: canonical experiment UUID and schedule SHA-256 are required", ErrInvalidExperimentRecord)
	}
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return experiment.WalkForwardSchedule{}, fmt.Errorf("begin walk-forward schedule read: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	var payload string
	err = tx.QueryRow(ctx, `SELECT schedule_payload::text
		FROM cip.experiment_walk_forward_schedules
		WHERE experiment_id=$1 AND schedule_fingerprint=$2`,
		experimentID, scheduleFingerprint).Scan(&payload)
	if errors.Is(err, pgx.ErrNoRows) {
		return experiment.WalkForwardSchedule{}, ErrWalkForwardScheduleNotFound
	}
	if err != nil {
		return experiment.WalkForwardSchedule{}, fmt.Errorf("read immutable walk-forward schedule: %w", err)
	}
	var schedule experiment.WalkForwardSchedule
	if err := json.Unmarshal([]byte(payload), &schedule); err != nil {
		return experiment.WalkForwardSchedule{}, fmt.Errorf("%w: decode walk-forward schedule: %v", ErrInvalidExperimentRecord, err)
	}
	if schedule.Fingerprint != scheduleFingerprint {
		return experiment.WalkForwardSchedule{}, fmt.Errorf("%w: persisted schedule key differs from payload", ErrInvalidExperimentRecord)
	}
	if err := experiment.ValidateWalkForwardSchedule(schedule); err != nil {
		return experiment.WalkForwardSchedule{}, fmt.Errorf("%w: persisted schedule integrity check failed: %v", ErrInvalidExperimentRecord, err)
	}
	if err := r.validatePersistedWindows(ctx, tx, experimentID, schedule); err != nil {
		return experiment.WalkForwardSchedule{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return experiment.WalkForwardSchedule{}, fmt.Errorf("commit walk-forward schedule read: %w", err)
	}
	return schedule, nil
}

func (r *ExperimentWalkForwardScheduleRepository) validatePersistedWindows(
	ctx context.Context,
	tx pgx.Tx,
	experimentID string,
	schedule experiment.WalkForwardSchedule,
) error {
	rows, err := tx.Query(ctx, `SELECT window_id, window_index, window_start, window_end,
		test_start, test_end, window_payload::text
		FROM cip.experiment_walk_forward_windows
		WHERE experiment_id=$1 AND schedule_fingerprint=$2
		ORDER BY window_index`, experimentID, schedule.Fingerprint)
	if err != nil {
		return fmt.Errorf("query persisted walk-forward windows: %w", err)
	}
	defer rows.Close()
	index := 0
	for rows.Next() {
		var id string
		var windowIndex int
		var windowStart, windowEnd, testStart, testEnd time.Time
		var windowPayload string
		if err := rows.Scan(&id, &windowIndex, &windowStart, &windowEnd, &testStart, &testEnd, &windowPayload); err != nil {
			return fmt.Errorf("scan persisted walk-forward window: %w", err)
		}
		if index >= len(schedule.Windows) {
			return fmt.Errorf("%w: persisted walk-forward schedule has extra windows", ErrInvalidExperimentRecord)
		}
		expected := schedule.Windows[index]
		expectedTest := expected.LeakageSafeSplit.Partitions[2].UsableRange
		expectedPayload, err := json.Marshal(expected)
		if err != nil {
			return fmt.Errorf("serialize expected walk-forward window: %w", err)
		}
		var persisted experiment.WalkForwardWindow
		if err := json.Unmarshal([]byte(windowPayload), &persisted); err != nil {
			return fmt.Errorf("%w: decode persisted walk-forward window: %v", ErrInvalidExperimentRecord, err)
		}
		if id != expected.ID || windowIndex != expected.Index ||
			!windowStart.Equal(expected.Range.Start) || !windowEnd.Equal(expected.Range.End) ||
			!testStart.Equal(expectedTest.Start) || !testEnd.Equal(expectedTest.End) ||
			persisted.ID != expected.ID || string(expectedPayload) != string(mustMarshalWalkForwardWindow(persisted)) {
			return fmt.Errorf("%w: persisted walk-forward window %d differs from canonical schedule", ErrInvalidExperimentRecord, expected.Index)
		}
		index++
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate persisted walk-forward windows: %w", err)
	}
	if index != len(schedule.Windows) {
		return fmt.Errorf("%w: persisted walk-forward window count = %d, want %d", ErrInvalidExperimentRecord, index, len(schedule.Windows))
	}
	return nil
}

func mustMarshalWalkForwardWindow(window experiment.WalkForwardWindow) []byte {
	payload, _ := json.Marshal(window)
	return payload
}
