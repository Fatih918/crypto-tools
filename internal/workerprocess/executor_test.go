package workerprocess

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/workerprotocol"
)

const (
	helperJobID         = "f8e5c6e4-9e36-4d8c-9e6d-8f5fbc7d1b10"
	helperCorrelationID = "4c0b8b3d-2f8a-4f1a-9c2b-5a6d8e7f9012"
)

func TestNewAppliesDefaultsAndRejectsInvalidLimits(t *testing.T) {
	executor, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	if executor.config.PythonExecutable != "python3" || executor.config.MaxFrameBytes != DefaultMaxFrameBytes {
		t.Fatalf("unexpected defaults: %#v", executor.config)
	}
	if _, err := New(Config{MaxFrameBytes: -1}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected invalid config error, got %v", err)
	}
}

func TestSingleResultFrameRequiresExactlyOneLine(t *testing.T) {
	valid := []byte("{\"status\":\"succeeded\"}\n")
	if _, err := singleResultFrame(valid); err != nil {
		t.Fatalf("valid frame rejected: %v", err)
	}
	for _, invalid := range [][]byte{
		nil,
		[]byte("{}"),
		[]byte("{}\n{}\n"),
		[]byte("{}\n\n"),
		[]byte("{}\r\n"),
	} {
		if _, err := singleResultFrame(invalid); err == nil {
			t.Fatalf("expected frame rejection for %q", invalid)
		}
	}
}

func TestExecuteUsesBoundedSubprocessAndValidatesJobBinding(t *testing.T) {
	if os.Getenv("CIP_WORKERPROCESS_HELPER") == "1" {
		if _, err := io.Copy(io.Discard, os.Stdin); err != nil {
			os.Exit(2)
		}
		_, _ = os.Stdout.WriteString("{\"schema_version\":\"cip.result.v1\",\"job_id\":\"" + helperJobID + "\",\"status\":\"succeeded\",\"started_at\":\"2026-12-02T10:00:00Z\",\"completed_at\":\"2026-12-02T10:00:01Z\",\"worker_version\":\"test\"}\n")
		os.Exit(0)
	}

	executor, err := New(Config{
		PythonExecutable: os.Args[0],
		Args:             []string{"-test.run=TestExecuteUsesBoundedSubprocessAndValidatesJobBinding"},
		Env:              []string{"CIP_WORKERPROCESS_HELPER=1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	job := workerprotocol.JobEnvelope{
		SchemaVersion: workerprotocol.JobSchemaVersion,
		JobID:         helperJobID,
		JobType:       "test.echo",
		CreatedAt:     time.Now().UTC(),
		CorrelationID: helperCorrelationID,
		Payload:       map[string]any{},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	result, err := executor.Execute(ctx, job)
	if err != nil {
		t.Fatal(err)
	}
	if result.JobID != helperJobID || result.Status != "succeeded" {
		t.Fatalf("unexpected result: %#v", result)
	}
}

func TestExecuteReturnsProcessDiagnosticsOnFailure(t *testing.T) {
	if os.Getenv("CIP_WORKERPROCESS_FAILURE_HELPER") == "1" {
		_, _ = io.Copy(io.Discard, os.Stdin)
		_, _ = os.Stderr.WriteString("expected helper failure\n")
		os.Exit(7)
	}

	executor, err := New(Config{
		PythonExecutable: os.Args[0],
		Args:             []string{"-test.run=TestExecuteReturnsProcessDiagnosticsOnFailure"},
		Env:              []string{"CIP_WORKERPROCESS_FAILURE_HELPER=1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	job := workerprotocol.JobEnvelope{
		SchemaVersion: workerprotocol.JobSchemaVersion,
		JobID:         helperJobID,
		JobType:       "test.failure",
		CreatedAt:     time.Now().UTC(),
		CorrelationID: helperCorrelationID,
		Payload:       map[string]any{},
	}
	_, err = executor.Execute(context.Background(), job)
	var processErr *ProcessError
	if !errors.As(err, &processErr) {
		t.Fatalf("expected ProcessError, got %v", err)
	}
	if processErr.ExitCode != 7 || !strings.Contains(processErr.Stderr, "expected helper failure") {
		t.Fatalf("unexpected process diagnostics: %#v", processErr)
	}
}
