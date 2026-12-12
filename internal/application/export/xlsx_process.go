package export

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const (
	defaultProcessOutputLimit = 64 * 1024
	defaultProcessMaxRows     = 500_000
	defaultProcessLineBytes   = 1024 * 1024
	defaultProcessInputBytes  = 512 * 1024 * 1024
)

var ErrXLSXProcess = errors.New("XLSX export process failed")

type XLSXProcessConfig struct {
	PythonExecutable string
	WorkingDir       string
	PythonSourceDir  string
	OutputPath       string
	MaxRows          int64
	MaxLineBytes     int
	MaxInputBytes    int64
	MaxOutputBytes   int
}

type XLSXHeaders struct {
	Metadata      json.RawMessage
	Metrics       json.RawMessage
	Configuration json.RawMessage
	Provenance    json.RawMessage
}

type XLSXProcess struct {
	config XLSXProcessConfig
	source *ReportSource
}

type processOutput struct {
	Status   string `json:"status"`
	Artifact string `json:"artifact"`
}

type cappedBuffer struct {
	data     []byte
	limit    int
	overflow bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	n := len(p)
	remaining := b.limit - len(b.data)
	if len(p) > remaining {
		b.overflow = true
		p = p[:max(remaining, 0)]
	}
	if len(p) > 0 {
		b.data = append(b.data, p...)
	}
	return n, nil
}

func NewXLSXProcess(config XLSXProcessConfig, source *ReportSource) (*XLSXProcess, error) {
	if source == nil {
		return nil, fmt.Errorf("%w: report source is required", ErrXLSXProcess)
	}
	if strings.TrimSpace(config.PythonExecutable) == "" {
		config.PythonExecutable = "python"
	}
	if strings.TrimSpace(config.OutputPath) == "" || !filepath.IsAbs(config.OutputPath) {
		return nil, fmt.Errorf("%w: an absolute output path is required", ErrXLSXProcess)
	}
	if config.MaxRows == 0 {
		config.MaxRows = defaultProcessMaxRows
	}
	if config.MaxLineBytes == 0 {
		config.MaxLineBytes = defaultProcessLineBytes
	}
	if config.MaxInputBytes == 0 {
		config.MaxInputBytes = defaultProcessInputBytes
	}
	if config.MaxOutputBytes == 0 {
		config.MaxOutputBytes = defaultProcessOutputLimit
	}
	if config.MaxRows < 1 || config.MaxLineBytes < 1 || config.MaxInputBytes < 1 || config.MaxOutputBytes < 1 {
		return nil, fmt.Errorf("%w: process limits must be positive", ErrXLSXProcess)
	}
	return &XLSXProcess{config: config, source: source}, nil
}

// Generate streams persisted report rows directly to the dedicated Python process.
// It never buffers a complete ledger or routes workbook bytes through stdout.
func (p *XLSXProcess) Generate(ctx context.Context, runID string, headers XLSXHeaders) (string, error) {
	if p == nil || p.source == nil {
		return "", fmt.Errorf("%w: process is not initialized", ErrXLSXProcess)
	}
	summary, err := p.source.ReadAndValidateSummary(ctx, runID)
	if err != nil {
		return "", err
	}
	var metadata struct {
		RunID               string `json:"run_id"`
		ResultFingerprint   string `json:"result_fingerprint"`
		ResultSchemaVersion int    `json:"result_schema_version"`
		ExportSchemaVersion int    `json:"export_schema_version"`
	}
	if err := json.Unmarshal(headers.Metadata, &metadata); err != nil ||
		metadata.RunID != summary.RunID ||
		metadata.ResultFingerprint != summary.ResultFingerprint ||
		metadata.ResultSchemaVersion != summary.ResultSchemaVersion ||
		metadata.ExportSchemaVersion <= 0 {
		return "", fmt.Errorf("%w: metadata header does not match persisted result summary", ErrXLSXProcess)
	}
	if !jsonEqual(headers.Metrics, summary.Metrics) {
		return "", fmt.Errorf("%w: metrics header does not match persisted result", ErrXLSXProcess)
	}
	for name, raw := range map[string]json.RawMessage{
		"metadata": headers.Metadata, "metrics": headers.Metrics,
		"configuration": headers.Configuration, "provenance": headers.Provenance,
	} {
		if !isJSONObject(raw) {
			return "", fmt.Errorf("%w: %s header must be a JSON object", ErrXLSXProcess, name)
		}
	}
	if err := os.MkdirAll(filepath.Dir(p.config.OutputPath), 0o700); err != nil {
		return "", fmt.Errorf("%w: prepare output directory: %v", ErrXLSXProcess, err)
	}
	if _, err := os.Lstat(p.config.OutputPath); err == nil {
		return "", fmt.Errorf("%w: staging output path already exists", ErrXLSXProcess)
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("%w: inspect staging output path: %v", ErrXLSXProcess, err)
	}

	reader, writer := io.Pipe()
	command := exec.CommandContext(ctx, p.config.PythonExecutable,
		"-m", "cip_compute.xlsx_export_stream",
		"--output", p.config.OutputPath,
		"--max-rows", fmt.Sprint(p.config.MaxRows),
		"--max-line-bytes", fmt.Sprint(p.config.MaxLineBytes),
		"--max-input-bytes", fmt.Sprint(p.config.MaxInputBytes),
	)
	command.Dir = p.config.WorkingDir
	if p.config.PythonSourceDir != "" {
		command.Env = append(os.Environ(), "PYTHONPATH="+p.config.PythonSourceDir)
	}
	command.Stdin = reader
	stdout := &cappedBuffer{limit: p.config.MaxOutputBytes}
	stderr := &cappedBuffer{limit: p.config.MaxOutputBytes}
	command.Stdout = stdout
	command.Stderr = stderr
	if err := command.Start(); err != nil {
		_ = reader.Close()
		_ = writer.Close()
		return "", fmt.Errorf("%w: start Python process: %v", ErrXLSXProcess, err)
	}

	writeDone := make(chan error, 1)
	go func() {
		writeDone <- p.writeStream(ctx, writer, runID, headers)
	}()
	waitErr := command.Wait()
	_ = reader.Close()
	writeErr := <-writeDone
	if stdout.overflow || stderr.overflow {
		_ = os.Remove(p.config.OutputPath)
		return "", fmt.Errorf("%w: Python process output exceeded %d bytes", ErrXLSXProcess, p.config.MaxOutputBytes)
	}
	if waitErr != nil || writeErr != nil {
		_ = os.Remove(p.config.OutputPath)
		return "", fmt.Errorf("%w: process=%v stream=%v stderr=%q", ErrXLSXProcess, waitErr, writeErr, strings.TrimSpace(string(stderr.data)))
	}
	if err := ctx.Err(); err != nil {
		_ = os.Remove(p.config.OutputPath)
		return "", err
	}
	var result processOutput
	decoder := json.NewDecoder(strings.NewReader(string(stdout.data)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&result); err != nil || result.Status != "succeeded" || result.Artifact != filepath.Base(p.config.OutputPath) {
		_ = os.Remove(p.config.OutputPath)
		return "", fmt.Errorf("%w: invalid success envelope: %q", ErrXLSXProcess, strings.TrimSpace(string(stdout.data)))
	}
	if err := ensureEOF(decoder); err != nil {
		_ = os.Remove(p.config.OutputPath)
		return "", fmt.Errorf("%w: trailing process output: %v", ErrXLSXProcess, err)
	}
	info, err := os.Lstat(p.config.OutputPath)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		_ = os.Remove(p.config.OutputPath)
		return "", fmt.Errorf("%w: Python process did not create a non-empty regular workbook", ErrXLSXProcess)
	}
	return p.config.OutputPath, nil
}

func (p *XLSXProcess) writeStream(ctx context.Context, destination *io.PipeWriter, runID string, headers XLSXHeaders) error {
	defer destination.Close()
	buffer := bufio.NewWriter(destination)
	write := func(value any) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		encoded, err := json.Marshal(value)
		if err != nil {
			return err
		}
		if len(encoded)+1 > p.config.MaxLineBytes {
			return fmt.Errorf("NDJSON record exceeds %d bytes", p.config.MaxLineBytes)
		}
		if _, err := buffer.Write(encoded); err != nil {
			return err
		}
		if err := buffer.WriteByte('\n'); err != nil {
			return err
		}
		return buffer.Flush()
	}
	for _, header := range []struct {
		kind  string
		value json.RawMessage
	}{
		{"metadata", headers.Metadata}, {"metrics", headers.Metrics},
		{"configuration", headers.Configuration}, {"provenance", headers.Provenance},
	} {
		if err := write(struct {
			Type  string          `json:"type"`
			Value json.RawMessage `json:"value"`
		}{header.kind, header.value}); err != nil {
			return err
		}
	}
	for _, ledger := range []string{TradeLedger, EquityLedger} {
		_, err := p.source.StreamLedger(ctx, runID, ledger, func(row json.RawMessage) error {
			return write(struct {
				Type   string          `json:"type"`
				Ledger string          `json:"ledger"`
				Value  json.RawMessage `json:"value"`
			}{"row", ledger, row})
		})
		if err != nil {
			return err
		}
	}
	if err := write(struct {
		Type string `json:"type"`
	}{"end"}); err != nil {
		return err
	}
	return buffer.Flush()
}

func jsonEqual(left, right json.RawMessage) bool {
	decode := func(raw json.RawMessage) ([]byte, error) {
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.UseNumber()
		var value any
		if err := decoder.Decode(&value); err != nil {
			return nil, err
		}
		return json.Marshal(value)
	}
	leftJSON, leftErr := decode(left)
	rightJSON, rightErr := decode(right)
	return leftErr == nil && rightErr == nil && bytes.Equal(leftJSON, rightJSON)
}

func isJSONObject(raw json.RawMessage) bool {
	var value map[string]json.RawMessage
	return len(raw) > 0 && json.Unmarshal(raw, &value) == nil && value != nil
}

func ensureEOF(decoder *json.Decoder) error {
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return errors.New("unexpected additional JSON value")
		}
		return err
	}
	return nil
}
