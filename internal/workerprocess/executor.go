// Package workerprocess runs isolated Python worker subprocesses.
package workerprocess

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"github.com/Fatih918/crypto-tools/internal/workerprotocol"
)

const (
	DefaultMaxFrameBytes  = 8 * 1024 * 1024
	DefaultMaxStderrBytes = 64 * 1024
)

var ErrInvalidConfig = errors.New("invalid worker process configuration")

type Config struct {
	PythonExecutable string
	Args             []string
	WorkingDir       string
	Env              []string
	MaxFrameBytes    int
	MaxStderrBytes   int
}

type Executor struct {
	config Config
}

type ProcessError struct {
	ExitCode int
	Stderr   string
	Cause    error
}

func (e *ProcessError) Error() string {
	message := fmt.Sprintf("Python worker process failed (exit code %d)", e.ExitCode)
	if e.Cause != nil {
		message += ": " + e.Cause.Error()
	}
	if e.Stderr != "" {
		message += ": " + e.Stderr
	}
	return message
}

func (e *ProcessError) Unwrap() error {
	return e.Cause
}

type limitedBuffer struct {
	buffer bytes.Buffer
	limit  int
}

func (b *limitedBuffer) Write(value []byte) (int, error) {
	remaining := b.limit - b.buffer.Len()
	if remaining > 0 {
		if len(value) > remaining {
			_, _ = b.buffer.Write(value[:remaining])
		} else {
			_, _ = b.buffer.Write(value)
		}
	}
	return len(value), nil
}

func New(config Config) (*Executor, error) {
	if strings.TrimSpace(config.PythonExecutable) == "" {
		config.PythonExecutable = "python3"
	}
	if len(config.Args) == 0 {
		config.Args = []string{"-m", "cip_compute.worker"}
	}
	if config.MaxFrameBytes == 0 {
		config.MaxFrameBytes = DefaultMaxFrameBytes
	}
	if config.MaxStderrBytes == 0 {
		config.MaxStderrBytes = DefaultMaxStderrBytes
	}
	if config.MaxFrameBytes < 1 || config.MaxStderrBytes < 0 {
		return nil, fmt.Errorf("%w: frame limit must be positive and stderr limit non-negative", ErrInvalidConfig)
	}
	return &Executor{config: config}, nil
}

// Execute starts one isolated worker process for one job and validates its single JSONL result.
func (e *Executor) Execute(ctx context.Context, job workerprotocol.JobEnvelope) (workerprotocol.JobResult, error) {
	frame, err := workerprotocol.EncodeJob(job)
	if err != nil {
		return workerprotocol.JobResult{}, fmt.Errorf("encode worker job: %w", err)
	}
	if len(frame)+1 > e.config.MaxFrameBytes {
		return workerprotocol.JobResult{}, fmt.Errorf("worker job frame exceeds %d bytes", e.config.MaxFrameBytes)
	}

	command := exec.CommandContext(ctx, e.config.PythonExecutable, e.config.Args...)
	command.Dir = e.config.WorkingDir
	if e.config.Env != nil {
		command.Env = append(os.Environ(), e.config.Env...)
	}

	stdin, err := command.StdinPipe()
	if err != nil {
		return workerprotocol.JobResult{}, fmt.Errorf("open worker stdin: %w", err)
	}
	stdout, err := command.StdoutPipe()
	if err != nil {
		return workerprotocol.JobResult{}, fmt.Errorf("open worker stdout: %w", err)
	}
	stderr := &limitedBuffer{limit: e.config.MaxStderrBytes}
	command.Stderr = stderr

	if err := command.Start(); err != nil {
		return workerprotocol.JobResult{}, fmt.Errorf("start Python worker: %w", err)
	}

	_, writeErr := stdin.Write(append(frame, '\n'))
	closeErr := stdin.Close()
	if writeErr != nil {
		_ = command.Process.Kill()
		_ = command.Wait()
		return workerprotocol.JobResult{}, fmt.Errorf("write worker job: %w", writeErr)
	}
	if closeErr != nil {
		_ = command.Process.Kill()
		_ = command.Wait()
		return workerprotocol.JobResult{}, fmt.Errorf("close worker stdin: %w", closeErr)
	}

	output, readErr := io.ReadAll(io.LimitReader(stdout, int64(e.config.MaxFrameBytes)+1))
	if readErr != nil {
		_ = command.Process.Kill()
		_ = command.Wait()
		return workerprotocol.JobResult{}, fmt.Errorf("read worker result: %w", readErr)
	}
	if len(output) > e.config.MaxFrameBytes {
		_ = command.Process.Kill()
		_ = command.Wait()
		return workerprotocol.JobResult{}, fmt.Errorf("worker result frame exceeds %d bytes", e.config.MaxFrameBytes)
	}
	waitErr := command.Wait()
	if waitErr != nil {
		exitCode := -1
		var exitError *exec.ExitError
		if errors.As(waitErr, &exitError) {
			exitCode = exitError.ExitCode()
		}
		return workerprotocol.JobResult{}, &ProcessError{
			ExitCode: exitCode,
			Stderr:   strings.TrimSpace(stderr.buffer.String()),
			Cause:    waitErr,
		}
	}

	frameResult, err := singleResultFrame(output)
	if err != nil {
		return workerprotocol.JobResult{}, err
	}
	result, err := workerprotocol.DecodeResult(frameResult, job.JobID)
	if err != nil {
		return workerprotocol.JobResult{}, fmt.Errorf("validate worker result: %w", err)
	}
	return result, nil
}

func singleResultFrame(output []byte) ([]byte, error) {
	if len(output) == 0 || output[len(output)-1] != '\n' || bytes.Count(output, []byte{'\n'}) != 1 {
		return nil, errors.New("worker must write exactly one newline-terminated result frame")
	}
	frame := bytes.TrimSuffix(output, []byte{'\n'})
	if len(frame) == 0 || bytes.ContainsAny(frame, "\r") {
		return nil, errors.New("worker result frame is empty or contains invalid line breaks")
	}
	return frame, nil
}
