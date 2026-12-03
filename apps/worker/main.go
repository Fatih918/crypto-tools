package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/platform/config"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
	"github.com/Fatih918/crypto-tools/internal/workerprocess"
	"github.com/Fatih918/crypto-tools/internal/workersupervisor"
)

func main() {
	if err := run(); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "worker:", err)
		os.Exit(1)
	}
}

func run() error {
	platformConfig, err := config.Load()
	if err != nil {
		return err
	}
	workerConfig, err := loadWorkerConfig()
	if err != nil {
		return err
	}
	if platformConfig.DatabaseURL == "" {
		return errors.New("CIP_DATABASE_URL is required by the worker")
	}

	level := slog.LevelInfo
	switch platformConfig.LogLevel {
	case "debug":
		level = slog.LevelDebug
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level}))
	logger.Info("starting compute worker",
		"worker_id", workerConfig.WorkerID,
		"python_executable", workerConfig.PythonExecutable,
		"python_working_dir", workerConfig.WorkingDir,
		"lease_duration", workerConfig.LeaseDuration,
		"heartbeat_interval", workerConfig.HeartbeatInterval,
		"poll_interval", workerConfig.PollInterval,
	)

	pool, err := database.Open(context.Background(), database.PoolConfig{
		URL:           platformConfig.DatabaseURL,
		MaxConns:      platformConfig.DatabaseMaxConns,
		MinConns:      platformConfig.DatabaseMinConns,
		HealthTimeout: platformConfig.DatabaseHealthTimeout,
	})
	if err != nil {
		return fmt.Errorf("connect to database: %w", err)
	}
	defer pool.Close()

	repository, err := jobs.NewRepository(pool)
	if err != nil {
		return fmt.Errorf("initialize job repository: %w", err)
	}
	executor, err := workerprocess.New(workerprocess.Config{
		PythonExecutable: workerConfig.PythonExecutable,
		Args:             []string{"-m", "cip_compute.worker"},
		WorkingDir:       workerConfig.WorkingDir,
		Env:              []string{"PYTHONPATH=" + workerConfig.PythonSourceDir},
	})
	if err != nil {
		return fmt.Errorf("initialize Python executor: %w", err)
	}
	supervisor, err := workersupervisor.New(repository, executor, workersupervisor.Config{
		WorkerID:          workerConfig.WorkerID,
		LeaseDuration:     workerConfig.LeaseDuration,
		HeartbeatInterval: workerConfig.HeartbeatInterval,
		PollInterval:      workerConfig.PollInterval,
		RetryDelay:        workerConfig.RetryDelay,
	})
	if err != nil {
		return fmt.Errorf("initialize worker supervisor: %w", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	logger.Info("compute worker is ready")
	if err := supervisor.Run(ctx); err != nil {
		return fmt.Errorf("run worker supervisor: %w", err)
	}
	logger.Info("compute worker stopped")
	return nil
}
