package export

import (
	"errors"
	"testing"
	"time"
)

func validMetadata() Metadata {
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	return Metadata{
		ExportID:            "a6c7d4f1-4f6e-4b82-9e1b-4f1d8c0a1234",
		RunID:               "b6c7d4f1-4f6e-4b82-9e1b-4f1d8c0a1234",
		ExportSchemaVersion: 1,
		Status:              StatusQueued,
		CreatedAt:           now,
		UpdatedAt:           now,
	}
}

func TestMetadataValidateQueued(t *testing.T) {
	if err := validMetadata().Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
}

func TestMetadataValidateAvailableRequiresVerifiedArtifactMetadata(t *testing.T) {
	m := validMetadata()
	m.Status = StatusAvailable
	m.StorageKey = "exports/opaque-key"
	m.ArtifactSHA256 = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	m.ArtifactBytes = 1024
	at := m.CreatedAt.Add(time.Minute)
	m.AvailableAt = &at
	m.UpdatedAt = at
	if err := m.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	m.ArtifactSHA256 = "not-a-digest"
	if err := m.Validate(); !errors.Is(err, ErrInvalidExport) {
		t.Fatalf("Validate() error = %v, want ErrInvalidExport", err)
	}
}

func TestMetadataValidateFailedHasNoPublishedArtifact(t *testing.T) {
	m := validMetadata()
	m.Status = StatusFailed
	m.FailureCode = "SOURCE_RESULT_UNAVAILABLE"
	if err := m.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	m.ArtifactBytes = 10
	if err := m.Validate(); !errors.Is(err, ErrInvalidExport) {
		t.Fatalf("Validate() error = %v, want ErrInvalidExport", err)
	}
}

func TestMetadataValidateRejectsLocalTimezoneAndUnknownStatus(t *testing.T) {
	m := validMetadata()
	m.CreatedAt = m.CreatedAt.In(time.FixedZone("offset", 7*60*60))
	m.UpdatedAt = m.CreatedAt
	if err := m.Validate(); !errors.Is(err, ErrInvalidExport) {
		t.Fatalf("Validate() error = %v, want ErrInvalidExport", err)
	}
	m = validMetadata()
	m.Status = "partial"
	if err := m.Validate(); !errors.Is(err, ErrInvalidExport) {
		t.Fatalf("Validate() error = %v, want ErrInvalidExport", err)
	}
}
