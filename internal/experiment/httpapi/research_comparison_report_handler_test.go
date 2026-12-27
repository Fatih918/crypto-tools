package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
)

type researchComparisonReportReaderStub struct {
	artifact  experiment.ResearchComparisonReportArtifact
	err       error
	gotID     string
	gotCohort string
}

func (s *researchComparisonReportReaderStub) Get(_ context.Context, experimentID, cohortFingerprint string) (experiment.ResearchComparisonReportArtifact, error) {
	s.gotID, s.gotCohort = experimentID, cohortFingerprint
	return s.artifact, s.err
}

const (
	researchComparisonExperimentID      = "11111111-1111-4111-8111-111111111111"
	researchComparisonCohortFingerprint = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
)

func TestResearchComparisonReportHandlerReturnsPersistedArtifact(t *testing.T) {
	reader := &researchComparisonReportReaderStub{artifact: experiment.ResearchComparisonReportArtifact{
		SchemaVersion: 1,
		Fingerprint:   strings.Repeat("b", 64),
		Identity:      experiment.ResearchComparisonIdentity{ImplementationID: "strategy-v1"},
		Cohort: experiment.ResearchComparisonCohort{Fingerprint: researchComparisonCohortFingerprint, Sources: []experiment.ResearchComparisonSource{
			{SourceID: "run-a"}, {SourceID: "run-b"},
		}},
		Report: experiment.ResearchComparisonMetricsReport{
			SchemaVersion: 1, PolicyVersion: 1, CohortFingerprint: researchComparisonCohortFingerprint, SourceCount: 2,
			Series: []experiment.ResearchComparisonMetricSeries{{
				Name:         experiment.ResearchMetricProfitFactor,
				Observations: []experiment.ResearchComparisonMetricObservation{{SourceID: "run-a", Status: "available", Value: "1.5"}},
				Summary:      experiment.ResearchComparisonMetricSummary{Name: experiment.ResearchMetricProfitFactor, Status: "available", SampleCount: 2, AvailableCount: 2, Mean: "1.35"},
			}},
		},
	}}
	path := "/api/v1/experiments/" + researchComparisonExperimentID + "/comparisons/" + researchComparisonCohortFingerprint + "/report"
	response := httptest.NewRecorder()
	NewResearchComparisonReportHandler(reader).ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	if reader.gotID != researchComparisonExperimentID || reader.gotCohort != researchComparisonCohortFingerprint {
		t.Fatalf("repository key = (%q, %q)", reader.gotID, reader.gotCohort)
	}
	for _, expected := range []string{
		`"artifact_fingerprint":"` + strings.Repeat("b", 64),
		`"cohort_fingerprint":"` + researchComparisonCohortFingerprint,
		`"source_count":2`,
		`"profit_factor"`,
		`"mean":"1.35"`,
	} {
		if !strings.Contains(response.Body.String(), expected) {
			t.Fatalf("response missing %q: %s", expected, response.Body.String())
		}
	}
	if response.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("cache control = %q", response.Header().Get("Cache-Control"))
	}
}

func TestResearchComparisonReportHandlerRejectsForeignArtifactAndInvalidRequests(t *testing.T) {
	path := "/api/v1/experiments/" + researchComparisonExperimentID + "/comparisons/" + researchComparisonCohortFingerprint + "/report"
	tests := []struct {
		name   string
		method string
		path   string
		reader *researchComparisonReportReaderStub
		want   int
	}{
		{name: "wrong method", method: http.MethodPost, path: path, reader: &researchComparisonReportReaderStub{}, want: http.StatusMethodNotAllowed},
		{name: "unexpected query", method: http.MethodGet, path: path + "?format=xlsx", reader: &researchComparisonReportReaderStub{}, want: http.StatusBadRequest},
		{name: "invalid UUID", method: http.MethodGet, path: strings.Replace(path, researchComparisonExperimentID, "bad-id", 1), reader: &researchComparisonReportReaderStub{}, want: http.StatusNotFound},
		{name: "invalid cohort", method: http.MethodGet, path: strings.Replace(path, researchComparisonCohortFingerprint, "bad-fingerprint", 1), reader: &researchComparisonReportReaderStub{}, want: http.StatusNotFound},
		{name: "missing", method: http.MethodGet, path: path, reader: &researchComparisonReportReaderStub{err: database.ErrResearchComparisonReportNotFound}, want: http.StatusNotFound},
		{name: "integrity", method: http.MethodGet, path: path, reader: &researchComparisonReportReaderStub{err: database.ErrInvalidResearchComparisonReport}, want: http.StatusInternalServerError},
		{name: "unavailable", method: http.MethodGet, path: path, reader: &researchComparisonReportReaderStub{err: errors.New("database unavailable")}, want: http.StatusServiceUnavailable},
		{name: "foreign cohort", method: http.MethodGet, path: path, reader: &researchComparisonReportReaderStub{artifact: experiment.ResearchComparisonReportArtifact{Cohort: experiment.ResearchComparisonCohort{Fingerprint: strings.Repeat("c", 64)}}}, want: http.StatusNotFound},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			NewResearchComparisonReportHandler(test.reader).ServeHTTP(response, httptest.NewRequest(test.method, test.path, nil))
			if response.Code != test.want {
				t.Fatalf("status = %d, want %d; body=%s", response.Code, test.want, response.Body.String())
			}
		})
	}
}

func TestResearchComparisonReportHandlerRequiresReader(t *testing.T) {
	path := "/api/v1/experiments/" + researchComparisonExperimentID + "/comparisons/" + researchComparisonCohortFingerprint + "/report"
	response := httptest.NewRecorder()
	NewResearchComparisonReportHandler(nil).ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusServiceUnavailable)
	}
}
