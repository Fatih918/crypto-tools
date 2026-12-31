package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	backtestapp "github.com/Fatih918/crypto-tools/internal/application/backtest"
	experimentapp "github.com/Fatih918/crypto-tools/internal/application/experiment"
	exportapp "github.com/Fatih918/crypto-tools/internal/application/export"
	intelligenceapp "github.com/Fatih918/crypto-tools/internal/application/intelligence"
	exportstorage "github.com/Fatih918/crypto-tools/internal/backtest/export/storage"
	backtesthttpapi "github.com/Fatih918/crypto-tools/internal/backtest/httpapi"
	experimenthttpapi "github.com/Fatih918/crypto-tools/internal/experiment/httpapi"
	"github.com/Fatih918/crypto-tools/internal/intelligence/httpapi"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/marketdata"
	"github.com/Fatih918/crypto-tools/internal/platform/config"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
	"github.com/Fatih918/crypto-tools/internal/platform/httpserver"
	"github.com/Fatih918/crypto-tools/internal/strategy"
	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	if err := run(); err != nil {
		_, _ = os.Stderr.WriteString("api: " + err.Error() + "\n")
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	level := slog.LevelInfo
	switch cfg.LogLevel {
	case "debug":
		level = slog.LevelDebug
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level}))
	slog.SetDefault(logger)

	var pool *pgxpool.Pool
	if cfg.DatabaseURL != "" {
		pool, err = database.Open(context.Background(), database.PoolConfig{
			URL:           cfg.DatabaseURL,
			MaxConns:      cfg.DatabaseMaxConns,
			MinConns:      cfg.DatabaseMinConns,
			HealthTimeout: cfg.DatabaseHealthTimeout,
		})
		if err != nil {
			return fmt.Errorf("initialize database: %w", err)
		}
		defer pool.Close()
		logger.Info("database connection established",
			"max_connections", cfg.DatabaseMaxConns,
			"min_connections", cfg.DatabaseMinConns,
		)
	} else {
		logger.Warn("database is not configured; running without database dependency")
	}

	var check httpserver.ReadinessCheck
	var scannerRepository *marketdata.Repository
	var riskAssessmentHandler http.Handler
	var backtestHandler http.Handler
	var finalTestReportHandler http.Handler
	var walkForwardWindowReportHandler http.Handler
	var walkForwardScheduleReportHandler http.Handler
	var researchComparisonReportHandler http.Handler
	var researchComparisonXLSXHandler http.Handler
	var researchComparisonAssemblyHandler http.Handler
	var validationSubmissionHandler http.Handler
	var sensitivityCandidateDispatchHandler http.Handler
	var validationReportHandler http.Handler
	var marketRegimePerformanceReportHandler http.Handler
	if pool != nil {
		check = pool.Ping
		scannerRepository, err = marketdata.NewRepository(pool)
		if err != nil {
			return fmt.Errorf("initialize market scanner repository: %w", err)
		}
		snapshotRepository, repositoryErr := database.NewRiskAssessmentSnapshotRepository(pool)
		if repositoryErr != nil {
			return fmt.Errorf("initialize risk assessment repository: %w", repositoryErr)
		}
		riskAssessmentService, serviceErr := intelligenceapp.NewRiskAssessmentService(snapshotRepository)
		if serviceErr != nil {
			return fmt.Errorf("initialize risk assessment service: %w", serviceErr)
		}
		riskAssessmentHandler = httpapi.NewRiskAssessmentHandler(riskAssessmentService, snapshotRepository)

		backtestRunRepository, runRepositoryErr := database.NewBacktestRunRepository(pool)
		if runRepositoryErr != nil {
			return fmt.Errorf("initialize backtest run repository: %w", runRepositoryErr)
		}
		backtestSubmissionService, submissionServiceErr := backtestapp.NewSubmissionService(pool, jobs.DefaultMaxPendingJobs)
		if submissionServiceErr != nil {
			return fmt.Errorf("initialize backtest submission service: %w", submissionServiceErr)
		}
		backtestCancellationService, cancellationServiceErr := backtestapp.NewCancellationService(pool)
		if cancellationServiceErr != nil {
			return fmt.Errorf("initialize backtest cancellation service: %w", cancellationServiceErr)
		}
		backtestResultRepository, resultRepositoryErr := database.NewBacktestResultRepository(pool)
		if resultRepositoryErr != nil {
			return fmt.Errorf("initialize backtest result repository: %w", resultRepositoryErr)
		}
		marketRegimeArtifactRepository, regimeArtifactRepositoryErr := database.NewExperimentMarketRegimeArtifactRepository(pool)
		if regimeArtifactRepositoryErr != nil {
			return fmt.Errorf("initialize market-regime artifact repository: %w", regimeArtifactRepositoryErr)
		}
		marketRegimeReportService, regimeReportServiceErr := experimentapp.NewMarketRegimePerformanceReportService(
			backtestRunRepository, backtestResultRepository, marketRegimeArtifactRepository,
		)
		if regimeReportServiceErr != nil {
			return fmt.Errorf("initialize market-regime performance report service: %w", regimeReportServiceErr)
		}
		marketRegimePerformanceReportHandler = experimenthttpapi.NewMarketRegimePerformanceReportHandler(marketRegimeReportService)
		runHandler := backtesthttpapi.NewBacktestHandler(backtestSubmissionService, backtestRunRepository, backtestCancellationService)
		resultHandler := backtesthttpapi.NewBacktestResultsHandler(backtestResultRepository)
		exportRepository, exportRepositoryErr := database.NewBacktestExportRepository(pool)
		if exportRepositoryErr != nil {
			return fmt.Errorf("initialize backtest export repository: %w", exportRepositoryErr)
		}
		exportStorageRoot := os.Getenv("CIP_EXPORT_STORAGE_DIR")
		if exportStorageRoot == "" {
			exportStorageRoot = filepath.Join("data", "exports")
		}
		exportStore, exportStoreErr := exportstorage.NewLocalFS(exportStorageRoot)
		if exportStoreErr != nil {
			return fmt.Errorf("initialize backtest export storage: %w", exportStoreErr)
		}
		exportSubmissionService, exportSubmissionErr := exportapp.NewSubmissionService(pool, jobs.DefaultMaxPendingJobs)
		if exportSubmissionErr != nil {
			return fmt.Errorf("initialize backtest export submission service: %w", exportSubmissionErr)
		}
		exportDownloadHandler := backtesthttpapi.NewBacktestExportDownloadHandler(exportRepository, exportStore)
		exportResourceHandler := backtesthttpapi.NewBacktestExportHandler(exportSubmissionService, exportRepository)
		backtestHandler = backtesthttpapi.NewBacktestAPI(runHandler, resultHandler, exportDownloadHandler, exportResourceHandler, marketRegimePerformanceReportHandler)
		finalTestEvidenceRepository, evidenceRepositoryErr := database.NewExperimentTestPartitionEvidenceRepository(pool)
		if evidenceRepositoryErr != nil {
			return fmt.Errorf("initialize final-test evidence report repository: %w", evidenceRepositoryErr)
		}
		finalTestReportHandler = experimenthttpapi.NewFinalTestReportHandler(finalTestEvidenceRepository)
		walkForwardEvidenceRepository, walkForwardEvidenceErr := database.NewExperimentWalkForwardWindowTestEvidenceRepository(pool)
		if walkForwardEvidenceErr != nil {
			return fmt.Errorf("initialize walk-forward window evidence report repository: %w", walkForwardEvidenceErr)
		}
		walkForwardWindowReportHandler = experimenthttpapi.NewWalkForwardWindowReportHandler(walkForwardEvidenceRepository)
		walkForwardScheduleRepository, scheduleRepositoryErr := database.NewExperimentWalkForwardScheduleReconciliationRepository(pool)
		if scheduleRepositoryErr != nil {
			return fmt.Errorf("initialize walk-forward schedule reconciliation repository: %w", scheduleRepositoryErr)
		}
		walkForwardScheduleReportHandler = experimenthttpapi.NewWalkForwardScheduleReportHandler(walkForwardScheduleRepository)
		researchComparisonRepository, comparisonRepositoryErr := database.NewExperimentResearchComparisonReportRepository(pool)
		if comparisonRepositoryErr != nil {
			return fmt.Errorf("initialize research comparison report repository: %w", comparisonRepositoryErr)
		}
		researchComparisonReportHandler = experimenthttpapi.NewResearchComparisonReportHandler(researchComparisonRepository)
		researchComparisonXLSXHandler = experimenthttpapi.NewResearchComparisonXLSXHandler(researchComparisonRepository)
		researchComparisonAssembler, assemblerErr := experimentapp.NewResearchComparisonAssembler(
			backtestRunRepository, backtestResultRepository, finalTestEvidenceRepository,
			walkForwardEvidenceRepository, researchComparisonRepository,
		)
		if assemblerErr != nil {
			return fmt.Errorf("initialize verified research comparison assembler: %w", assemblerErr)
		}
		researchComparisonAssemblyHandler = experimenthttpapi.NewResearchComparisonAssemblyHandler(researchComparisonAssembler)
		validationSubmissionService, validationSubmissionErr := experimentapp.NewPostgresValidationProtocolSubmissionService(pool, jobs.DefaultMaxPendingJobs)
		if validationSubmissionErr != nil {
			return fmt.Errorf("initialize validation submission service: %w", validationSubmissionErr)
		}
		validationSubmissionHandler = experimenthttpapi.NewValidationSubmissionHandler(validationSubmissionService)
		validationRepository, validationRepositoryErr := database.NewExperimentValidationRepository(pool)
		if validationRepositoryErr != nil {
			return fmt.Errorf("initialize validation report source repository: %w", validationRepositoryErr)
		}
		validationReportRepository, validationReportRepositoryErr := database.NewExperimentValidationReportRepository(pool)
		if validationReportRepositoryErr != nil {
			return fmt.Errorf("initialize validation report repository: %w", validationReportRepositoryErr)
		}
		validationUncertaintyRepository, validationUncertaintyRepositoryErr := database.NewExperimentValidationUncertaintyRepository(pool)
		if validationUncertaintyRepositoryErr != nil {
			return fmt.Errorf("initialize validation uncertainty repository: %w", validationUncertaintyRepositoryErr)
		}
		executionStressEvidenceRepository, executionStressEvidenceRepositoryErr := database.NewExperimentExecutionStressEvidenceRepository(pool)
		if executionStressEvidenceRepositoryErr != nil {
			return fmt.Errorf("initialize execution stress evidence repository: %w", executionStressEvidenceRepositoryErr)
		}
		executionStressEvidenceResolver, executionStressEvidenceResolverErr := experimentapp.NewExecutionStressEvidenceResolver(backtestRunRepository, backtestResultRepository)
		if executionStressEvidenceResolverErr != nil {
			return fmt.Errorf("initialize execution stress evidence resolver: %w", executionStressEvidenceResolverErr)
		}
		executionStressEvidenceService, executionStressEvidenceServiceErr := experimentapp.NewExecutionStressEvidenceService(
			executionStressEvidenceResolver, executionStressEvidenceRepository, validationRepository,
		)
		if executionStressEvidenceServiceErr != nil {
			return fmt.Errorf("initialize execution stress evidence service: %w", executionStressEvidenceServiceErr)
		}
		researchTrialLineageRepository, researchTrialLineageRepositoryErr := database.NewExperimentResearchTrialLineageRepository(pool)
		if researchTrialLineageRepositoryErr != nil {
			return fmt.Errorf("initialize research trial lineage repository: %w", researchTrialLineageRepositoryErr)
		}
		validationReportAssembler, validationReportAssemblerErr := experimentapp.NewValidationReportAssembler(
			validationRepository, validationRepository, backtestRunRepository, backtestResultRepository,
			validationUncertaintyRepository, executionStressEvidenceService, researchTrialLineageRepository, validationReportRepository,
		)
		if validationReportAssemblerErr != nil {
			return fmt.Errorf("initialize validation report assembler: %w", validationReportAssemblerErr)
		}
		validationReportHandler = experimenthttpapi.NewValidationReportHandler(validationReportAssembler, validationReportRepository)
		sensitivityStrategyCatalog := strategy.NewCatalog()
		if err := sensitivityStrategyCatalog.Register(backtestapp.InverseHeadShouldersV1Definition()); err != nil {
			return fmt.Errorf("register sensitivity strategy definition: %w", err)
		}
		sensitivityDispatchService, sensitivityDispatchErr := experimentapp.NewPostgresSensitivityCandidateDispatchService(pool, jobs.DefaultMaxPendingJobs, sensitivityStrategyCatalog)
		if sensitivityDispatchErr != nil {
			return fmt.Errorf("initialize sensitivity candidate dispatch service: %w", sensitivityDispatchErr)
		}
		sensitivityCandidateDispatchHandler = experimenthttpapi.NewSensitivityCandidateDispatchHandler(sensitivityDispatchService)
	} else {
		backtestHandler = backtesthttpapi.NewBacktestAPI(backtesthttpapi.NewBacktestHandler(nil, nil, nil), backtesthttpapi.NewBacktestResultsHandler(nil), nil, nil)
		finalTestReportHandler = experimenthttpapi.NewFinalTestReportHandler(nil)
		walkForwardWindowReportHandler = experimenthttpapi.NewWalkForwardWindowReportHandler(nil)
		walkForwardScheduleReportHandler = experimenthttpapi.NewWalkForwardScheduleReportHandler(nil)
		researchComparisonReportHandler = experimenthttpapi.NewResearchComparisonReportHandler(nil)
		researchComparisonXLSXHandler = experimenthttpapi.NewResearchComparisonXLSXHandler(nil)
		researchComparisonAssemblyHandler = experimenthttpapi.NewResearchComparisonAssemblyHandler(nil)
		validationSubmissionHandler = experimenthttpapi.NewValidationSubmissionHandler(nil)
		validationReportHandler = experimenthttpapi.NewValidationReportHandler(nil, nil)
		sensitivityCandidateDispatchHandler = experimenthttpapi.NewSensitivityCandidateDispatchHandler(nil)
		marketRegimePerformanceReportHandler = experimenthttpapi.NewMarketRegimePerformanceReportHandler(nil)
	}
	experimentReportHandler := experimenthttpapi.NewExperimentReportAPI(finalTestReportHandler, walkForwardWindowReportHandler, walkForwardScheduleReportHandler, researchComparisonReportHandler, researchComparisonXLSXHandler, researchComparisonAssemblyHandler, validationSubmissionHandler, sensitivityCandidateDispatchHandler, validationReportHandler)
	scannerHandler := marketdata.NewScannerHandler(scannerRepository)
	server := httpserver.NewWithBacktestHandler(cfg.HTTPAddr, logger, check, scannerHandler, riskAssessmentHandler, backtestHandler, experimentReportHandler)
	serverErrors := make(chan error, 1)
	go func() {
		logger.Info("starting API", "address", cfg.HTTPAddr, "environment", cfg.Environment)
		serverErrors <- server.ListenAndServe()
	}()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	select {
	case err := <-serverErrors:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	logger.Info("shutting down API")
	if err := server.Shutdown(shutdownCtx); err != nil {
		return err
	}
	if err := <-serverErrors; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
