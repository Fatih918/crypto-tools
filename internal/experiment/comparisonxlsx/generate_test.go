package comparisonxlsx

import (
	"archive/zip"
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/Fatih918/crypto-tools/internal/backtest"
	"github.com/Fatih918/crypto-tools/internal/experiment"
)

func fixtureArtifact() experiment.ResearchComparisonReportArtifact {
	sources := []experiment.ResearchComparisonSource{
		{SourceID: "run-a", IdentityFingerprint: strings.Repeat("a", 64), InputFingerprint: strings.Repeat("b", 64), ResultFingerprint: strings.Repeat("c", 64), EvidenceFingerprint: strings.Repeat("d", 64)},
		{SourceID: "run-b", IdentityFingerprint: strings.Repeat("a", 64), InputFingerprint: strings.Repeat("e", 64), ResultFingerprint: strings.Repeat("f", 64), EvidenceFingerprint: strings.Repeat("1", 64)},
	}
	series := []experiment.ResearchComparisonMetricSeries{{
		Name: experiment.ResearchMetricProfitFactor,
		Observations: []experiment.ResearchComparisonMetricObservation{
			{SourceID: "run-a", Status: backtest.MetricAvailable, Value: "1.234567890123456789"},
			{SourceID: "run-b", Status: backtest.MetricUndefined},
		},
		Summary: experiment.ResearchComparisonMetricSummary{
			Name: experiment.ResearchMetricProfitFactor, Status: backtest.MetricAvailable,
			SampleCount: 2, AvailableCount: 1, UndefinedCount: 1,
			Mean: "1.234567890123", Median: "1.234567890123", Minimum: "1.234567890123", Maximum: "1.234567890123",
		},
	}}
	return experiment.ResearchComparisonReportArtifact{
		SchemaVersion: 1, Fingerprint: strings.Repeat("9", 64),
		Identity: experiment.ResearchComparisonIdentity{
			Strategy:         backtest.StrategyIdentity{ID: "fixture", Version: 1},
			ImplementationID: "fixture-v1", EngineVersion: "engine-v1",
		},
		Cohort: experiment.ResearchComparisonCohort{
			Fingerprint: strings.Repeat("8", 64), IdentityFingerprint: strings.Repeat("a", 64), Sources: sources,
		},
		Report: experiment.ResearchComparisonMetricsReport{
			SchemaVersion: 1, PolicyVersion: 1, CohortFingerprint: strings.Repeat("8", 64), SourceCount: 2, Series: series,
		},
	}
}

func TestGenerateProducesWorkbookWithFourBoundSheetsAndExactValues(t *testing.T) {
	data, err := Generate(fixtureArtifact(), "11111111-1111-4111-8111-111111111111")
	if err != nil {
		t.Fatal(err)
	}
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, file := range reader.File {
		r, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(r)
		_ = r.Close()
		if err != nil {
			t.Fatal(err)
		}
		files[file.Name] = string(body)
	}
	for _, name := range []string{"[Content_Types].xml", "xl/workbook.xml", "xl/worksheets/sheet1.xml", "xl/worksheets/sheet2.xml", "xl/worksheets/sheet3.xml", "xl/worksheets/sheet4.xml"} {
		if files[name] == "" {
			t.Fatalf("missing workbook part %s", name)
		}
	}
	for _, sheet := range []string{"Summary", "Cohort", "Metrics", "Observations"} {
		if !strings.Contains(files["xl/workbook.xml"], `name="`+sheet+`"`) {
			t.Fatalf("missing sheet %s", sheet)
		}
	}
	if !strings.Contains(files["xl/worksheets/sheet4.xml"], "1.234567890123456789") {
		t.Fatal("exact metric observation precision was not preserved")
	}
	if !strings.Contains(files["xl/worksheets/sheet4.xml"], "undefined") {
		t.Fatal("undefined metric status was not exported")
	}
}

func TestGenerateWritesUntrustedTextAsInlineString(t *testing.T) {
	artifact := fixtureArtifact()
	artifact.Cohort.Sources[0].SourceID = "=HYPERLINK(\"https://invalid\")"
	artifact.Report.Series[0].Observations[0].SourceID = artifact.Cohort.Sources[0].SourceID
	data, err := Generate(artifact, "11111111-1111-4111-8111-111111111111")
	if err != nil {
		t.Fatal(err)
	}
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	var cohortSheet string
	for _, file := range reader.File {
		if file.Name == "xl/worksheets/sheet2.xml" {
			r, _ := file.Open()
			body, _ := io.ReadAll(r)
			_ = r.Close()
			cohortSheet = string(body)
		}
	}
	if !strings.Contains(cohortSheet, `t="inlineStr"`) || !strings.Contains(cohortSheet, "=HYPERLINK(") {
		t.Fatal("untrusted source text was not encoded as an inline string")
	}
}

func TestGenerateRejectsInconsistentArtifactShape(t *testing.T) {
	artifact := fixtureArtifact()
	artifact.Report.Series[0].Observations[1].SourceID = "wrong-source"
	if _, err := Generate(artifact, "11111111-1111-4111-8111-111111111111"); err == nil {
		t.Fatal("expected inconsistent observation source order to be rejected")
	}
	artifact = fixtureArtifact()
	artifact.Cohort.Sources = artifact.Cohort.Sources[:1]
	if _, err := Generate(artifact, "11111111-1111-4111-8111-111111111111"); err == nil {
		t.Fatal("expected undersized cohort to be rejected")
	}
}
