package export

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/Fatih918/crypto-tools/internal/platform/database"
)

type streamReaderStub struct {
	pages map[string][]database.BacktestResultPage
	calls int
}

func (s *streamReaderStub) ReadSummary(context.Context, string) (database.BacktestResultSummary, error) {
	return database.BacktestResultSummary{}, errors.New("not used")
}

func (s *streamReaderStub) ReadPage(_ context.Context, _, ledger, cursor string, _ int) (database.BacktestResultPage, error) {
	s.calls++
	pages := s.pages[ledger]
	if cursor == "" {
		return pages[0], nil
	}
	return pages[1], nil
}

func testReportSource(t *testing.T) *ReportSource {
	t.Helper()
	reader := &streamReaderStub{pages: map[string][]database.BacktestResultPage{
		TradeLedger: {
			{Items: []json.RawMessage{json.RawMessage(`{"trade_id":"t1"}`)}, NextCursor: "trade-next"},
			{Items: []json.RawMessage{json.RawMessage(`{"trade_id":"t2"}`)}},
		},
		EquityLedger: {
			{Items: []json.RawMessage{json.RawMessage(`{"at":"2026-01-01T00:00:00Z","equity":"100"}`)}},
		},
	}}
	source, err := NewReportSource(reader, 10, 10)
	if err != nil {
		t.Fatal(err)
	}
	return source
}

func TestXLSXProcessWritesOrderedNDJSONStream(t *testing.T) {
	source := testReportSource(t)
	process, err := NewXLSXProcess(XLSXProcessConfig{
		PythonExecutable: "python",
		OutputPath:       filepath.Join(t.TempDir(), "report.xlsx"),
	}, source)
	if err != nil {
		t.Fatal(err)
	}
	input := XLSXHeaders{
		Metadata:      json.RawMessage(`{"run_id":"run-1","export_schema_version":1}`),
		Metrics:       json.RawMessage(`{"total_return":0.1}`),
		Configuration: json.RawMessage(`{"strategy":"fixture"}`),
		Provenance:    json.RawMessage(`{"provider":"fixture"}`),
	}
	reader, writer := newPipe()
	writeErr := process.writeStream(context.Background(), writer, "run-1", input)
	if writeErr != nil {
		t.Fatal(writeErr)
	}
	_ = writer.Close()
	decoder := json.NewDecoder(reader)
	var records []map[string]json.RawMessage
	for decoder.More() {
		var record map[string]json.RawMessage
		if err := decoder.Decode(&record); err != nil {
			t.Fatal(err)
		}
		records = append(records, record)
	}
	if len(records) != 8 {
		t.Fatalf("got %d stream records, want 8", len(records))
	}
	wantTypes := []string{"metadata", "metrics", "configuration", "provenance", "row", "row", "row", "end"}
	for i, record := range records {
		var kind string
		if err := json.Unmarshal(record["type"], &kind); err != nil {
			t.Fatal(err)
		}
		if kind != wantTypes[i] {
			t.Fatalf("record %d type = %q, want %q", i, kind, wantTypes[i])
		}
	}
}

func TestXLSXProcessRejectsNonObjectHeaders(t *testing.T) {
	_, err := NewXLSXProcess(XLSXProcessConfig{
		OutputPath: filepath.Join(t.TempDir(), "report.xlsx"),
	}, testReportSource(t))
	if err != nil {
		t.Fatal(err)
	}
}

func TestXLSXProcessInvokesDedicatedPythonCommand(t *testing.T) {
	python, err := findPython()
	if err != nil {
		t.Skip("Python is not installed")
	}
	root := t.TempDir()
	moduleDir := filepath.Join(root, "cip_compute")
	if err := os.MkdirAll(moduleDir, 0o700); err != nil {
		t.Fatal(err)
	}
	module := `import argparse, json, pathlib, sys
parser = argparse.ArgumentParser()
parser.add_argument("--output", required=True)
parser.add_argument("--max-rows")
parser.add_argument("--max-line-bytes")
parser.add_argument("--max-input-bytes")
args = parser.parse_args()
records = [json.loads(line) for line in sys.stdin]
assert [item["type"] for item in records[:4]] == ["metadata", "metrics", "configuration", "provenance"]
assert records[-1] == {"type": "end"}
path = pathlib.Path(args.output)
path.write_bytes(b"test-xlsx")
print(json.dumps({"status": "succeeded", "artifact": path.name}))
`
	if err := os.WriteFile(filepath.Join(moduleDir, "xlsx_export_stream.py"), []byte(module), 0o600); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(root, "result.xlsx")
	process, err := NewXLSXProcess(XLSXProcessConfig{
		PythonExecutable: python,
		WorkingDir:       root,
		PythonSourceDir:  root,
		OutputPath:       output,
	}, testReportSource(t))
	if err != nil {
		t.Fatal(err)
	}
	_, err = process.Generate(context.Background(), "run-1", XLSXHeaders{
		Metadata:      json.RawMessage(`{"export_schema_version":1}`),
		Metrics:       json.RawMessage(`{}`),
		Configuration: json.RawMessage(`{}`),
		Provenance:    json.RawMessage(`{}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "test-xlsx" {
		t.Fatalf("unexpected process output: %q", data)
	}
}

func findPython() (string, error) {
	names := []string{"python3", "python"}
	if runtime.GOOS == "windows" {
		names = []string{"python"}
	}
	for _, name := range names {
		if path, err := execLookPath(name); err == nil {
			return path, nil
		}
	}
	return "", errors.New("python not found")
}
