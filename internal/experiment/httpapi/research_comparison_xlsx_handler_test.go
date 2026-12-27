package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Fatih918/crypto-tools/internal/backtest"
	"github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
)

type comparisonXLSXReaderStub struct {
	artifact experiment.ResearchComparisonReportArtifact
	err      error
	calls    int
}

func (s *comparisonXLSXReaderStub) Get(_ context.Context, _, _ string) (experiment.ResearchComparisonReportArtifact, error) {
	s.calls++
	return s.artifact, s.err
}

func comparisonXLSXFixture() experiment.ResearchComparisonReportArtifact {
	cohortFingerprint := strings.Repeat("8", 64)
	identityFingerprint := strings.Repeat("a", 64)
	sources := []experiment.ResearchComparisonSource{
		{SourceID: "run-a", IdentityFingerprint: identityFingerprint, InputFingerprint: strings.Repeat("b", 64), ResultFingerprint: strings.Repeat("c", 64), EvidenceFingerprint: strings.Repeat("d", 64)},
		{SourceID: "run-b", IdentityFingerprint: identityFingerprint, InputFingerprint: strings.Repeat("e", 64), ResultFingerprint: strings.Repeat("f", 64), EvidenceFingerprint: strings.Repeat("1", 64)},
	}
	series := []experiment.ResearchComparisonMetricSeries{{
		Name: experiment.ResearchMetricProfitFactor,
		Observations: []experiment.ResearchComparisonMetricObservation{
			{SourceID: "run-a", Status: backtest.MetricAvailable, Value: "1.5"},
			{SourceID: "run-b", Status: backtest.MetricUndefined},
		},
		Summary: experiment.ResearchComparisonMetricSummary{
			Name: experiment.ResearchMetricProfitFactor, Status: backtest.MetricAvailable,
			SampleCount: 2, AvailableCount: 1, UndefinedCount: 1,
			Mean: "1.5", Median: "1.5", Minimum: "1.5", Maximum: "1.5",
		},
	}}
	return experiment.ResearchComparisonReportArtifact{
		SchemaVersion: 1, Fingerprint: strings.Repeat("9", 64),
		Identity: experiment.ResearchComparisonIdentity{
			Strategy:         backtest.StrategyIdentity{ID: "fixture", Version: 1},
			ImplementationID: "fixture-v1", EngineVersion: "engine-v1",
		},
		Cohort: experiment.ResearchComparisonCohort{
			Fingerprint: cohortFingerprint, IdentityFingerprint: identityFingerprint, Sources: sources,
		},
		Report: experiment.ResearchComparisonMetricsReport{
			SchemaVersion: 1, PolicyVersion: 1, CohortFingerprint: cohortFingerprint, SourceCount: 2, Series: series,
		},
	}
}

const comparisonXLSXPath = "/api/v1/experiments/11111111-1111-4111-8111-111111111111/comparisons/" + "8888888888888888888888888888888888888888888888888888888888888888" + "/report.xlsx"

func TestResearchComparisonXLSXHandlerReturnsWorkbookFromVerifiedReader(t *testing.T) {
	reader := &comparisonXLSXReaderStub{artifact: comparisonXLSXFixture()}
	response := httptest.NewRecorder()
	NewResearchComparisonXLSXHandler(reader).ServeHTTP(response, httptest.NewRequest(http.MethodGet, comparisonXLSXPath, nil))
	if response.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if reader.calls != 1 {
		t.Fatalf("reader calls=%d, want 1", reader.calls)
	}
	if response.Header().Get("Content-Type") != comparisonXLSXContentType {
		t.Fatalf("content type=%q", response.Header().Get("Content-Type"))
	}
	if !strings.Contains(response.Header().Get("Content-Disposition"), ".xlsx") {
		t.Fatalf("content disposition=%q", response.Header().Get("Content-Disposition"))
	}
	if response.Header().Get("X-Artifact-SHA256") != strings.Repeat("9", 64) {
		t.Fatal("missing artifact digest header")
	}
	if len(response.Body.Bytes()) < 100 || !strings.HasPrefix(string(response.Body.Bytes()), "PK") {
		t.Fatal("response is not an XLSX ZIP package")
	}
}

func TestResearchComparisonXLSXHandlerMapsRepositoryAndRequestErrors(t *testing.T) {
	cases := []struct {
		name, method, path string
		reader             *comparisonXLSXReaderStub
		want               int
	}{
		{name: "wrong method", method: http.MethodPost, path: comparisonXLSXPath, reader: &comparisonXLSXReaderStub{}, want: http.StatusMethodNotAllowed},
		{name: "query", method: http.MethodGet, path: comparisonXLSXPath + "?format=csv", reader: &comparisonXLSXReaderStub{}, want: http.StatusBadRequest},
		{name: "invalid fingerprint", method: http.MethodGet, path: strings.Replace(comparisonXLSXPath, strings.Repeat("8", 64), "bad", 1), reader: &comparisonXLSXReaderStub{}, want: http.StatusNotFound},
		{name: "missing", method: http.MethodGet, path: comparisonXLSXPath, reader: &comparisonXLSXReaderStub{err: database.ErrResearchComparisonReportNotFound}, want: http.StatusNotFound},
		{name: "integrity", method: http.MethodGet, path: comparisonXLSXPath, reader: &comparisonXLSXReaderStub{err: database.ErrInvalidResearchComparisonReport}, want: http.StatusInternalServerError},
		{name: "unavailable", method: http.MethodGet, path: comparisonXLSXPath, reader: &comparisonXLSXReaderStub{err: errors.New("db unavailable")}, want: http.StatusServiceUnavailable},
		{name: "foreign cohort", method: http.MethodGet, path: comparisonXLSXPath, reader: &comparisonXLSXReaderStub{artifact: experiment.ResearchComparisonReportArtifact{Cohort: experiment.ResearchComparisonCohort{Fingerprint: strings.Repeat("7", 64)}}}, want: http.StatusNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			NewResearchComparisonXLSXHandler(tc.reader).ServeHTTP(response, httptest.NewRequest(tc.method, tc.path, nil))
			if response.Code != tc.want {
				t.Fatalf("status=%d want=%d body=%s", response.Code, tc.want, response.Body.String())
			}
		})
	}
}

func TestResearchComparisonXLSXHandlerRequiresReader(t *testing.T) {
	response := httptest.NewRecorder()
	NewResearchComparisonXLSXHandler(nil).ServeHTTP(response, httptest.NewRequest(http.MethodGet, comparisonXLSXPath, nil))
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status=%d", response.Code)
	}
}
