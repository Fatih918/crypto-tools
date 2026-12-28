package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Fatih918/crypto-tools/internal/application/backtest"
	appExperiment "github.com/Fatih918/crypto-tools/internal/application/experiment"
	backtestExport "github.com/Fatih918/crypto-tools/internal/application/export"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/platform/config"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
	"github.com/Fatih918/crypto-tools/internal/strategy"
	"github.com/Fatih918/crypto-tools/internal/workermetrics"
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
		"metrics_addr", workerConfig.MetricsAddr,
		"python_executable", workerConfig.PythonExecutable,
		"python_working_dir", workerConfig.WorkingDir,
		"lease_duration", workerConfig.LeaseDuration,
		"backtest_max_dataset_candles", workerConfig.BacktestMaxDatasetCandles,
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
	runRepository, err := database.NewBacktestRunRepository(pool)
	if err != nil {
		return fmt.Errorf("initialize backtest run repository: %w", err)
	}
	datasetResolver, err := backtest.NewPostgresDatasetResolverWithConfig(pool, backtest.PostgresDatasetResolverConfig{
		MaxCandles: workerConfig.BacktestMaxDatasetCandles,
	})
	if err != nil {
		return fmt.Errorf("initialize backtest dataset resolver: %w", err)
	}
	strategies := backtest.NewStrategyExecutorRegistry()
	if err := strategies.Register(backtest.NewInverseHeadShouldersV1Executor()); err != nil {
		return fmt.Errorf("register inverse head-and-shoulders v1 strategy: %w", err)
	}
	executionPipeline, err := backtest.NewExecutionPipeline(runRepository, datasetResolver, strategies)
	if err != nil {
		return fmt.Errorf("initialize backtest execution pipeline: %w", err)
	}
	startFinalizer, err := backtest.NewStartFinalizationService(pool)
	if err != nil {
		return fmt.Errorf("initialize backtest start finalizer: %w", err)
	}
	successFinalizer, err := backtest.NewSuccessFinalizationService(pool)
	if err != nil {
		return fmt.Errorf("initialize backtest success finalizer: %w", err)
	}
	failureFinalizer, err := backtest.NewFailureFinalizationService(pool)
	if err != nil {
		return fmt.Errorf("initialize backtest failure finalizer: %w", err)
	}
	backtestHandler, err := backtest.NewManagedHandler(executionPipeline, startFinalizer, successFinalizer, failureFinalizer)
	if err != nil {
		return fmt.Errorf("initialize backtest managed handler: %w", err)
	}
	experimentHandler, err := appExperiment.NewPostgresManagedHandler(pool, executionPipeline)
	if err != nil {
		return fmt.Errorf("initialize experiment managed handler: %w", err)
	}

	partitionHandler, err := appExperiment.NewPostgresManagedPartitionHandler(pool, executionPipeline)
	if err != nil {
		return fmt.Errorf("initialize experiment partition managed handler: %w", err)
	}
	finalTestHandler, err := appExperiment.NewPostgresManagedTestPartitionHandler(pool, executionPipeline)
	if err != nil {
		return fmt.Errorf("initialize experiment final-test managed handler: %w", err)
	}

	walkForwardWindowTestHandler, err := appExperiment.NewPostgresManagedWalkForwardWindowTestHandler(pool, executionPipeline)
	if err != nil {
		return fmt.Errorf("initialize walk-forward window test managed handler: %w", err)
	}
	validationEvaluationHandler, err := appExperiment.NewPostgresManagedValidationEvaluationHandler(pool, executionPipeline)
	if err != nil {
		return fmt.Errorf("initialize validation evaluation managed handler: %w", err)
	}

	strategyCatalog := strategy.NewCatalog()
	if err := strategyCatalog.Register(backtest.InverseHeadShouldersV1Definition()); err != nil {
		return fmt.Errorf("register sensitivity strategy definition: %w", err)
	}
	sensitivityCandidateHandler, err := appExperiment.NewPostgresManagedSensitivityCandidateHandler(pool, executionPipeline, strategyCatalog)
	if err != nil {
		return fmt.Errorf("initialize sensitivity candidate managed handler: %w", err)
	}

	evidenceRepository, err := database.NewExperimentPartitionSampleEvidenceRepository(pool)
	if err != nil {
		return fmt.Errorf("initialize partition sample evidence repository: %w", err)
	}
	evidenceProcessor, err := appExperiment.NewPartitionEvidenceAssemblyProcessor(pool, evidenceRepository, appExperiment.PartitionEvidenceAssemblyConfig{
		WorkerID: workerConfig.WorkerID,
		Logger:   logger,
	})
	if err != nil {
		return fmt.Errorf("initialize partition evidence assembly processor: %w", err)
	}

	exportHandler, err := backtestExport.NewManagedHandler(pool, backtestExport.ManagedHandlerConfig{
		PythonExecutable: workerConfig.PythonExecutable,
		WorkingDir:       workerConfig.WorkingDir,
		PythonSourceDir:  workerConfig.PythonSourceDir,
		StagingDir:       workerConfig.ExportStagingDir,
		StorageRoot:      workerConfig.ExportStorageDir,
		MaxArtifactBytes: workerConfig.ExportMaxArtifactBytes,
	})
	if err != nil {
		return fmt.Errorf("initialize XLSX export managed handler: %w", err)
	}

	metrics := workermetrics.New()
	supervisor, err := workersupervisor.New(repository, executor, workersupervisor.Config{
		WorkerID:          workerConfig.WorkerID,
		LeaseDuration:     workerConfig.LeaseDuration,
		HeartbeatInterval: workerConfig.HeartbeatInterval,
		PollInterval:      workerConfig.PollInterval,
		RetryDelay:        workerConfig.RetryDelay,
		Observer:          metrics,
		ManagedHandlers: buildManagedJobHandlers(
			backtestHandler, experimentHandler, partitionHandler, finalTestHandler, walkForwardWindowTestHandler, validationEvaluationHandler, sensitivityCandidateHandler, exportHandler,
		),
	})
	if err != nil {
		return fmt.Errorf("initialize worker supervisor: %w", err)
	}

	mux := http.NewServeMux()
	mux.Handle("GET /metrics", metrics)
	metricsServer := &http.Server{
		Addr:              workerConfig.MetricsAddr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       30 * time.Second,
	}
	serverErr := make(chan error, 1)
	go func() {
		err := metricsServer.ListenAndServe()
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
		}
	}()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	logger.Info("compute worker is ready", "metrics_addr", workerConfig.MetricsAddr)
	workerErr := make(chan error, 1)
	go func() {
		workerErr <- supervisor.Run(ctx)
	}()
	evidenceErr := make(chan error, 1)
	go func() {
		evidenceErr <- evidenceProcessor.Run(ctx)
	}()

	var runErr error
	select {
	case err := <-serverErr:
		stop()
		<-workerErr
		<-evidenceErr
		runErr = fmt.Errorf("serve worker metrics: %w", err)
	case err := <-workerErr:
		stop()
		<-evidenceErr
		if err != nil && !errors.Is(err, context.Canceled) {
			runErr = fmt.Errorf("run worker supervisor: %w", err)
		}
	case err := <-evidenceErr:
		stop()
		<-workerErr
		if err != nil && !errors.Is(err, context.Canceled) {
			runErr = fmt.Errorf("run partition evidence assembly processor: %w", err)
		}
	case <-ctx.Done():
		<-workerErr
		<-evidenceErr
	}

	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelShutdown()
	if err := metricsServer.Shutdown(shutdownCtx); err != nil {
		shutdownErr := fmt.Errorf("shutdown worker metrics server: %w", err)
		if runErr != nil {
			return errors.Join(runErr, shutdownErr)
		}
		return shutdownErr
	}
	if runErr != nil {
		return runErr
	}
	logger.Info("compute worker stopped")
	return nil
}
