// Package comparisonxlsx creates a bounded, deterministic XLSX view of a
// persisted research comparison artifact. It never recalculates metrics.
package comparisonxlsx

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
	"unicode"
	"unicode/utf8"

	"github.com/Fatih918/crypto-tools/internal/experiment"
)

const (
	maxSources = 5000
)

var ErrInvalidArtifact = errors.New("invalid comparison XLSX artifact")

type cellSheet struct {
	name string
	rows [][]string
}

// Generate validates only the report's structural bindings, then serializes
// the persisted values as inline strings to preserve exact decimal precision
// and prevent spreadsheet formula interpretation.
func Generate(artifact experiment.ResearchComparisonReportArtifact, experimentID string) ([]byte, error) {
	sheets, err := buildSheets(artifact, experimentID)
	if err != nil {
		return nil, err
	}
	var output bytes.Buffer
	zw := zip.NewWriter(&output)
	files := []struct {
		name string
		body string
	}{
		{"[Content_Types].xml", contentTypesXML(len(sheets))},
		{"_rels/.rels", rootRelationshipsXML()},
		{"xl/workbook.xml", workbookXML(sheets)},
		{"xl/_rels/workbook.xml.rels", workbookRelationshipsXML(len(sheets))},
	}
	for i, sheet := range sheets {
		files = append(files, struct{ name, body string }{
			name: fmt.Sprintf("xl/worksheets/sheet%d.xml", i+1),
			body: worksheetXML(sheet.rows),
		})
	}
	for _, file := range files {
		header := &zip.FileHeader{Name: file.name, Method: zip.Deflate}
		header.SetModTime(time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC))
		writer, createErr := zw.CreateHeader(header)
		if createErr != nil {
			_ = zw.Close()
			return nil, fmt.Errorf("create XLSX part %s: %w", file.name, createErr)
		}
		if _, writeErr := io.WriteString(writer, file.body); writeErr != nil {
			_ = zw.Close()
			return nil, fmt.Errorf("write XLSX part %s: %w", file.name, writeErr)
		}
	}
	if err := zw.Close(); err != nil {
		return nil, fmt.Errorf("finish XLSX package: %w", err)
	}
	return output.Bytes(), nil
}

func buildSheets(a experiment.ResearchComparisonReportArtifact, experimentID string) ([]cellSheet, error) {
	if a.SchemaVersion != experiment.ResearchComparisonReportArtifactSchemaVersion ||
		strings.TrimSpace(experimentID) == "" || strings.TrimSpace(a.Fingerprint) == "" ||
		strings.TrimSpace(a.Cohort.Fingerprint) == "" ||
		len(a.Cohort.Sources) < 2 || len(a.Cohort.Sources) > maxSources ||
		a.Report.SourceCount != len(a.Cohort.Sources) ||
		a.Report.CohortFingerprint != a.Cohort.Fingerprint ||
		a.Report.SchemaVersion != 1 || a.Report.PolicyVersion != experiment.ResearchComparisonMetricsPolicyVersion ||
		len(a.Report.Series) == 0 || len(a.Report.Series) > 9 {
		return nil, fmt.Errorf("%w: artifact header or source count is invalid", ErrInvalidArtifact)
	}

	summary := cellSheet{name: "Summary", rows: [][]string{
		{"field", "value"},
		{"experiment_id", experimentID},
		{"artifact_schema_version", strconv.Itoa(a.SchemaVersion)},
		{"artifact_fingerprint", a.Fingerprint},
		{"cohort_fingerprint", a.Cohort.Fingerprint},
		{"identity_fingerprint", a.Cohort.IdentityFingerprint},
		{"source_count", strconv.Itoa(a.Report.SourceCount)},
		{"metrics_policy_version", strconv.Itoa(a.Report.PolicyVersion)},
		{"strategy", a.Identity.Strategy.ID},
		{"strategy_version", strconv.Itoa(a.Identity.Strategy.Version)},
		{"implementation_id", a.Identity.ImplementationID},
		{"engine_version", a.Identity.EngineVersion},
		{"dataset_fingerprint", a.Identity.DatasetFingerprint},
		{"scope_fingerprint", a.Identity.ScopeFingerprint},
		{"universe_policy_fingerprint", a.Identity.UniversePolicyFingerprint},
		{"execution_fingerprint", a.Identity.ExecutionFingerprint},
		{"cost_fingerprint", a.Identity.CostFingerprint},
		{"portfolio_fingerprint", a.Identity.PortfolioFingerprint},
	}}

	cohort := cellSheet{name: "Cohort", rows: [][]string{{
		"source_id", "identity_fingerprint", "input_fingerprint", "result_fingerprint", "evidence_fingerprint",
	}}}
	for _, source := range a.Cohort.Sources {
		cohort.rows = append(cohort.rows, []string{
			source.SourceID, source.IdentityFingerprint, source.InputFingerprint,
			source.ResultFingerprint, source.EvidenceFingerprint,
		})
	}

	metrics := cellSheet{name: "Metrics", rows: [][]string{{
		"metric", "status", "sample_count", "available_count", "unavailable_count",
		"undefined_count", "mean", "median", "minimum", "maximum",
	}}}
	observations := cellSheet{name: "Observations", rows: [][]string{{
		"metric", "source_id", "status", "value",
	}}}
	for _, series := range a.Report.Series {
		if len(series.Observations) != len(a.Cohort.Sources) ||
			series.Summary.SampleCount != len(a.Cohort.Sources) ||
			series.Summary.AvailableCount+series.Summary.UnavailableCount+series.Summary.UndefinedCount != series.Summary.SampleCount {
			return nil, fmt.Errorf("%w: metric %s has inconsistent observation counts", ErrInvalidArtifact, series.Name)
		}
		s := series.Summary
		metrics.rows = append(metrics.rows, []string{
			string(series.Name), string(s.Status), strconv.Itoa(s.SampleCount),
			strconv.Itoa(s.AvailableCount), strconv.Itoa(s.UnavailableCount),
			strconv.Itoa(s.UndefinedCount), s.Mean, s.Median, s.Minimum, s.Maximum,
		})
		for index, observation := range series.Observations {
			if observation.SourceID != a.Cohort.Sources[index].SourceID {
				return nil, fmt.Errorf("%w: metric %s observations are not in cohort order", ErrInvalidArtifact, series.Name)
			}
			observations.rows = append(observations.rows, []string{
				string(series.Name), observation.SourceID, string(observation.Status), observation.Value,
			})
		}
	}
	sheets := []cellSheet{summary, cohort, metrics, observations}
	for _, sheet := range sheets {
		for _, row := range sheet.rows {
			for _, value := range row {
				if !validCellText(value) {
					return nil, fmt.Errorf("%w: sheet %s contains invalid or oversized cell text", ErrInvalidArtifact, sheet.name)
				}
			}
		}
	}
	return sheets, nil
}

func validCellText(value string) bool {
	if !utf8.ValidString(value) || utf8.RuneCountInString(value) > 32767 {
		return false
	}
	for _, character := range value {
		if unicode.IsControl(character) && character != 9 && character != 10 && character != 13 {
			return false
		}
	}
	return true
}

func worksheetXML(rows [][]string) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?><worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>`)
	for rowIndex, row := range rows {
		fmt.Fprintf(&b, `<row r="%d">`, rowIndex+1)
		for columnIndex, value := range row {
			fmt.Fprintf(&b, `<c r="%s%d" t="inlineStr"><is><t xml:space="preserve">`, columnName(columnIndex+1), rowIndex+1)
			_ = xml.EscapeText(&b, []byte(value))
			b.WriteString("</t></is></c>")
		}
		b.WriteString("</row>")
	}
	b.WriteString("</sheetData></worksheet>")
	return b.String()
}

func columnName(number int) string {
	var result string
	for number > 0 {
		number--
		result = string(rune('A'+number%26)) + result
		number /= 26
	}
	return result
}

func contentTypesXML(sheetCount int) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/>`)
	for i := 1; i <= sheetCount; i++ {
		fmt.Fprintf(&b, `<Override PartName="/xl/worksheets/sheet%d.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>`, i)
	}
	b.WriteString("</Types>")
	return b.String()
}

func rootRelationshipsXML() string {
	return `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/></Relationships>`
}

func workbookXML(sheets []cellSheet) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?><workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets>`)
	for i, sheet := range sheets {
		fmt.Fprintf(&b, `<sheet name="%s" sheetId="%d" r:id="rId%d"/>`, sheet.name, i+1, i+1)
	}
	b.WriteString("</sheets></workbook>")
	return b.String()
}

func workbookRelationshipsXML(sheetCount int) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">`)
	for i := 1; i <= sheetCount; i++ {
		fmt.Fprintf(&b, `<Relationship Id="rId%d" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet%d.xml"/>`, i, i)
	}
	b.WriteString("</Relationships>")
	return b.String()
}
