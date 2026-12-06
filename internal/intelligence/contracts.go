package intelligence

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

type EvidenceStatus string

const (
	EvidenceObserved    EvidenceStatus = "observed"
	EvidenceMissing     EvidenceStatus = "missing"
	EvidenceStale       EvidenceStatus = "stale"
	EvidenceUnsupported EvidenceStatus = "unsupported"
	EvidenceConflicted  EvidenceStatus = "conflicted"
)

type FindingStatus string

const (
	FindingSupported        FindingStatus = "supported"
	FindingInsufficientData FindingStatus = "insufficient_data"
)

type RiskSeverity string

const (
	SeverityUnknown     RiskSeverity = "unknown"
	SeverityInformative RiskSeverity = "informational"
	SeverityLow         RiskSeverity = "low"
	SeverityMedium      RiskSeverity = "medium"
	SeverityHigh        RiskSeverity = "high"
	SeverityCritical    RiskSeverity = "critical"
)

type AssessmentStatus string

const (
	AssessmentComplete         AssessmentStatus = "complete"
	AssessmentPartial          AssessmentStatus = "partial"
	AssessmentInsufficientData AssessmentStatus = "insufficient_data"
)

// Evidence is an auditable observation or an explicit statement that a
// requested data point could not be established. Values are decimal strings
// where numeric precision matters; domain consumers must not infer missing
// values from zero values.
type Evidence struct {
	ID         string
	Category   string
	Metric     string
	Status     EvidenceStatus
	Value      string
	Unit       string
	Source     string
	Reference  string
	ObservedAt time.Time
	Reason     string
}

// Finding is an explainable risk statement. EvidenceIDs must refer to evidence
// included in the same assessment so the finding remains independently auditable.
type Finding struct {
	ID          string
	Category    string
	Status      FindingStatus
	Severity    RiskSeverity
	Title       string
	Summary     string
	EvidenceIDs []string
}

// Assessment groups evidence and findings for one canonical asset at a point
// in time. A numeric aggregate risk score is deliberately not part of this
// initial contract; scoring policy will be introduced only with explicit
// coverage and calibration rules.
type Assessment struct {
	ID          string
	AssetID     string
	Status      AssessmentStatus
	GeneratedAt time.Time
	Evidence    []Evidence
	Findings    []Finding
}

var ErrInvalidAssessment = errors.New("invalid risk assessment")

func (e Evidence) Validate() error {
	if strings.TrimSpace(e.ID) == "" || strings.TrimSpace(e.Category) == "" || strings.TrimSpace(e.Metric) == "" {
		return fmt.Errorf("%w: evidence id, category, and metric are required", ErrInvalidAssessment)
	}
	switch e.Status {
	case EvidenceObserved:
		if strings.TrimSpace(e.Value) == "" || strings.TrimSpace(e.Source) == "" || e.ObservedAt.IsZero() {
			return fmt.Errorf("%w: observed evidence requires value, source, and observed_at", ErrInvalidAssessment)
		}
		if strings.TrimSpace(e.Reason) != "" {
			return fmt.Errorf("%w: observed evidence must not include a failure reason", ErrInvalidAssessment)
		}
	case EvidenceMissing, EvidenceStale, EvidenceUnsupported, EvidenceConflicted:
		if strings.TrimSpace(e.Reason) == "" {
			return fmt.Errorf("%w: non-observed evidence requires a reason", ErrInvalidAssessment)
		}
	default:
		return fmt.Errorf("%w: unknown evidence status %q", ErrInvalidAssessment, e.Status)
	}
	return nil
}

func (f Finding) Validate() error {
	if strings.TrimSpace(f.ID) == "" || strings.TrimSpace(f.Category) == "" ||
		strings.TrimSpace(f.Title) == "" || strings.TrimSpace(f.Summary) == "" {
		return fmt.Errorf("%w: finding id, category, title, and summary are required", ErrInvalidAssessment)
	}
	switch f.Status {
	case FindingSupported:
		if !knownSeverity(f.Severity) || f.Severity == SeverityUnknown {
			return fmt.Errorf("%w: supported finding requires a known severity", ErrInvalidAssessment)
		}
		if len(f.EvidenceIDs) == 0 {
			return fmt.Errorf("%w: supported finding requires evidence", ErrInvalidAssessment)
		}
	case FindingInsufficientData:
		if f.Severity != SeverityUnknown {
			return fmt.Errorf("%w: insufficient-data finding must use unknown severity", ErrInvalidAssessment)
		}
	default:
		return fmt.Errorf("%w: unknown finding status %q", ErrInvalidAssessment, f.Status)
	}
	seen := make(map[string]struct{}, len(f.EvidenceIDs))
	for _, id := range f.EvidenceIDs {
		if strings.TrimSpace(id) == "" {
			return fmt.Errorf("%w: evidence references must not be empty", ErrInvalidAssessment)
		}
		if _, exists := seen[id]; exists {
			return fmt.Errorf("%w: duplicate evidence reference %q", ErrInvalidAssessment, id)
		}
		seen[id] = struct{}{}
	}
	return nil
}

func (a Assessment) Validate() error {
	if strings.TrimSpace(a.ID) == "" || strings.TrimSpace(a.AssetID) == "" || a.GeneratedAt.IsZero() {
		return fmt.Errorf("%w: assessment id, asset id, and generated_at are required", ErrInvalidAssessment)
	}
	switch a.Status {
	case AssessmentComplete, AssessmentPartial, AssessmentInsufficientData:
	default:
		return fmt.Errorf("%w: unknown assessment status %q", ErrInvalidAssessment, a.Status)
	}

	evidenceIDs := make(map[string]struct{}, len(a.Evidence))
	for _, evidence := range a.Evidence {
		if err := evidence.Validate(); err != nil {
			return err
		}
		if _, exists := evidenceIDs[evidence.ID]; exists {
			return fmt.Errorf("%w: duplicate evidence id %q", ErrInvalidAssessment, evidence.ID)
		}
		evidenceIDs[evidence.ID] = struct{}{}
	}

	findingIDs := make(map[string]struct{}, len(a.Findings))
	for _, finding := range a.Findings {
		if err := finding.Validate(); err != nil {
			return err
		}
		if _, exists := findingIDs[finding.ID]; exists {
			return fmt.Errorf("%w: duplicate finding id %q", ErrInvalidAssessment, finding.ID)
		}
		findingIDs[finding.ID] = struct{}{}
		for _, evidenceID := range finding.EvidenceIDs {
			if _, exists := evidenceIDs[evidenceID]; !exists {
				return fmt.Errorf("%w: finding %q references unknown evidence %q", ErrInvalidAssessment, finding.ID, evidenceID)
			}
		}
	}
	return nil
}

func knownSeverity(severity RiskSeverity) bool {
	switch severity {
	case SeverityUnknown, SeverityInformative, SeverityLow, SeverityMedium, SeverityHigh, SeverityCritical:
		return true
	default:
		return false
	}
}
