package export

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

type Status string

const (
	StatusQueued    Status = "queued"
	StatusRunning   Status = "running"
	StatusAvailable Status = "available"
	StatusFailed    Status = "failed"
)

var (
	ErrInvalidExport = errors.New("invalid backtest export")
	sha256Pattern    = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

type Metadata struct {
	ExportID            string     `json:"export_id"`
	RunID               string     `json:"run_id"`
	ExportSchemaVersion int        `json:"export_schema_version"`
	Status              Status     `json:"status"`
	StorageKey          string     `json:"-"`
	ArtifactSHA256      string     `json:"artifact_sha256,omitempty"`
	ArtifactBytes       int64      `json:"artifact_bytes,omitempty"`
	AttemptCount        int        `json:"attempt_count"`
	FailureCode         string     `json:"failure_code,omitempty"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
	AvailableAt         *time.Time `json:"available_at,omitempty"`
}

// Validate enforces the metadata invariants shared by persistence and API layers.
// Storage keys are intentionally excluded from JSON responses.
func (m Metadata) Validate() error {
	if strings.TrimSpace(m.ExportID) == "" || strings.TrimSpace(m.ExportID) != m.ExportID {
		return fmt.Errorf("%w: canonical export ID is required", ErrInvalidExport)
	}
	if strings.TrimSpace(m.RunID) == "" || strings.TrimSpace(m.RunID) != m.RunID {
		return fmt.Errorf("%w: canonical run ID is required", ErrInvalidExport)
	}
	if m.ExportSchemaVersion <= 0 || m.AttemptCount < 0 {
		return fmt.Errorf("%w: schema version and attempt count are out of range", ErrInvalidExport)
	}
	if m.CreatedAt.IsZero() || m.UpdatedAt.IsZero() || m.CreatedAt.Location() != time.UTC || m.UpdatedAt.Location() != time.UTC || m.UpdatedAt.Before(m.CreatedAt) {
		return fmt.Errorf("%w: timestamps must be ordered explicit UTC values", ErrInvalidExport)
	}
	switch m.Status {
	case StatusQueued, StatusRunning:
		if m.StorageKey != "" || m.ArtifactSHA256 != "" || m.ArtifactBytes != 0 || m.AvailableAt != nil || m.FailureCode != "" {
			return fmt.Errorf("%w: non-terminal export cannot expose artifact or failure metadata", ErrInvalidExport)
		}
	case StatusAvailable:
		if strings.TrimSpace(m.StorageKey) == "" || strings.TrimSpace(m.StorageKey) != m.StorageKey || !sha256Pattern.MatchString(m.ArtifactSHA256) || m.ArtifactBytes <= 0 || m.AvailableAt == nil || m.AvailableAt.IsZero() || m.AvailableAt.Location() != time.UTC || m.AvailableAt.Before(m.CreatedAt) || m.FailureCode != "" {
			return fmt.Errorf("%w: available export requires valid artifact metadata", ErrInvalidExport)
		}
	case StatusFailed:
		if strings.TrimSpace(m.FailureCode) == "" || m.ArtifactSHA256 != "" || m.ArtifactBytes != 0 || m.AvailableAt != nil {
			return fmt.Errorf("%w: failed export requires a failure code and no published artifact", ErrInvalidExport)
		}
	default:
		return fmt.Errorf("%w: unsupported status %q", ErrInvalidExport, m.Status)
	}
	return nil
}
