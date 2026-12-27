package database

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/Fatih918/crypto-tools/internal/backtest"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	ErrBacktestResultNotFound = errors.New("backtest result not found")
	ErrBacktestResultConflict = errors.New("backtest result already exists")
	ErrInvalidBacktestResult  = errors.New("invalid backtest result")
)

const backtestResultSchemaVersion = 1

type BacktestResultRepository struct{ db backtestRunDB }

type backtestResultSnapshot struct {
	Simulation backtest.PortfolioSimulationResult `json:"simulation"`
	Metrics    backtest.PerformanceMetrics        `json:"metrics"`
}

func NewBacktestResultRepository(db backtestRunDB) (*BacktestResultRepository, error) {
	if db == nil {
		return nil, errors.New("PostgreSQL database is required")
	}
	return &BacktestResultRepository{db: db}, nil
}

// Store persists a complete successful run output atomically. A second write
// for the same run is rejected; no partial child rows survive a failed write.
func (r *BacktestResultRepository) Store(ctx context.Context, simulation backtest.PortfolioSimulationResult, metrics backtest.PerformanceMetrics) error {
	if r == nil || r.db == nil {
		return errors.New("backtest result repository is not initialized")
	}
	if err := simulation.Validate(); err != nil {
		return fmt.Errorf("%w: simulation: %v", ErrInvalidBacktestResult, err)
	}
	if err := metrics.Policy.Validate(); err != nil {
		return fmt.Errorf("%w: metrics policy: %v", ErrInvalidBacktestResult, err)
	}
	if metrics.TradeCount != len(simulation.Trades) {
		return fmt.Errorf("%w: metric trade count does not match simulation", ErrInvalidBacktestResult)
	}
	if strings.TrimSpace(simulation.RunID) != simulation.RunID {
		return fmt.Errorf("%w: canonical run ID is required", ErrInvalidBacktestResult)
	}

	tradingPolicy, err := json.Marshal(simulation.TradingCosts)
	if err != nil {
		return err
	}
	carryPolicy, err := json.Marshal(simulation.CarryCosts)
	if err != nil {
		return err
	}

	tx, err := r.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin result persistence: %w", err)
	}
	defer tx.Rollback(ctx)

	var status, manifestJSON string
	err = tx.QueryRow(ctx, `SELECT e.status, r.manifest::text
		FROM cip.backtest_run_events e
		JOIN cip.backtest_runs r ON r.run_id = e.run_id
		WHERE e.run_id = $1 ORDER BY e.event_id DESC LIMIT 1 FOR UPDATE OF r`, simulation.RunID).Scan(&status, &manifestJSON)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrBacktestRunNotFound
	}
	if err != nil {
		return fmt.Errorf("read backtest run state and manifest: %w", err)
	}
	if status != string(backtest.BacktestRunSucceeded) {
		return fmt.Errorf("%w: run must be succeeded before results can be stored", ErrInvalidBacktestResult)
	}
	manifest, err := decodeBacktestRunManifest([]byte(manifestJSON))
	if err != nil {
		return fmt.Errorf("%w: decode parent manifest: %v", ErrInvalidBacktestResult, err)
	}
	if manifest.RunID != simulation.RunID ||
		manifest.Input.TradingCosts != simulation.TradingCosts ||
		manifest.Input.CarryCosts != simulation.CarryCosts ||
		manifest.Input.Performance != metrics.Policy {
		return fmt.Errorf("%w: result policies or run identity differ from immutable manifest", ErrInvalidBacktestResult)
	}

	if simulation.DatasetFingerprint != "" && simulation.DatasetFingerprint != manifest.Input.Dataset.Fingerprint {
		return fmt.Errorf("%w: result dataset fingerprint differs from immutable run manifest", ErrInvalidBacktestResult)
	}
	// The immutable run manifest is authoritative for result dataset identity.
	// Bind it before hashing so Store and Get reconstruct the same snapshot.
	simulation.DatasetFingerprint = manifest.Input.Dataset.Fingerprint
	snapshot := backtestResultSnapshot{Simulation: simulation, Metrics: metrics}
	fingerprint, err := fingerprintBacktestResult(snapshot)
	if err != nil {
		return fmt.Errorf("%w: fingerprint: %v", ErrInvalidBacktestResult, err)
	}

	_, err = tx.Exec(ctx, `INSERT INTO cip.backtest_run_results
		(run_id, result_schema_version, result_fingerprint, trading_cost_policy, carry_cost_policy)
		VALUES ($1, $2, $3, $4::jsonb, $5::jsonb)`,
		simulation.RunID, backtestResultSchemaVersion, fingerprint, string(tradingPolicy), string(carryPolicy))
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return fmt.Errorf("%w: %s", ErrBacktestResultConflict, simulation.RunID)
		}
		return fmt.Errorf("insert result envelope: %w", err)
	}

	for _, trade := range simulation.Trades {
		payload, marshalErr := json.Marshal(trade)
		if marshalErr != nil {
			return marshalErr
		}
		if _, err = tx.Exec(ctx, `INSERT INTO cip.backtest_trade_records
			(run_id, trade_id, instrument_id, timeframe, side, entry_at, exit_at, gross_pnl, net_pnl, payload)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10::jsonb)`,
			simulation.RunID, trade.TradeID, trade.InstrumentID, trade.Timeframe, string(trade.Side),
			trade.EntryAt, trade.ExitAt, trade.GrossPnL, trade.NetPnL, string(payload)); err != nil {
			return fmt.Errorf("insert trade %s: %w", trade.TradeID, err)
		}
	}
	for i, point := range simulation.Equity {
		if _, err = tx.Exec(ctx, `INSERT INTO cip.backtest_equity_points
			(run_id, point_index, observed_at, cash, equity, open_positions) VALUES ($1,$2,$3,$4,$5,$6)`,
			simulation.RunID, i, point.At, point.Cash, point.Equity, point.OpenPositions); err != nil {
			return fmt.Errorf("insert equity point %d: %w", i, err)
		}
	}
	for _, record := range simulation.CarryRecords {
		payload, marshalErr := json.Marshal(record)
		if marshalErr != nil {
			return marshalErr
		}
		if _, err = tx.Exec(ctx, `INSERT INTO cip.backtest_carry_records
			(run_id, record_id, trade_id, kind, instrument_id, occurred_at, source_id, cost, payload)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9::jsonb)`,
			simulation.RunID, record.ID, record.TradeID, record.Kind, record.InstrumentID, record.At, record.SourceID, record.Cost, string(payload)); err != nil {
			return fmt.Errorf("insert carry record %s: %w", record.ID, err)
		}
	}
	for i, rejection := range simulation.Rejections {
		if _, err = tx.Exec(ctx, `INSERT INTO cip.backtest_order_rejections
			(run_id, rejection_index, candidate_id, occurred_at, reason) VALUES ($1,$2,$3,$4,$5)`,
			simulation.RunID, i, rejection.CandidateID, rejection.At, rejection.Reason); err != nil {
			return fmt.Errorf("insert order rejection %d: %w", i, err)
		}
	}
	metricPayload, err := json.Marshal(metrics)
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO cip.backtest_performance_metrics
		(run_id, policy_id, policy_version, payload) VALUES ($1,$2,$3,$4::jsonb)`,
		simulation.RunID, metrics.Policy.ID, metrics.Policy.Version, string(metricPayload)); err != nil {
		return fmt.Errorf("insert performance metrics: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit backtest result: %w", err)
	}
	return nil
}

// StoreInTx persists a complete result for a running run without taking
// ownership of the transaction. It is intended for atomic worker finalization.
func (r *BacktestResultRepository) StoreInTx(ctx context.Context, tx pgx.Tx, simulation backtest.PortfolioSimulationResult, metrics backtest.PerformanceMetrics) error {
	if r == nil || r.db == nil || tx == nil {
		return errors.New("backtest result repository and transaction are required")
	}
	if err := simulation.Validate(); err != nil {
		return fmt.Errorf("%w: simulation: %v", ErrInvalidBacktestResult, err)
	}
	if err := metrics.Policy.Validate(); err != nil {
		return fmt.Errorf("%w: metrics policy: %v", ErrInvalidBacktestResult, err)
	}
	if metrics.TradeCount != len(simulation.Trades) {
		return fmt.Errorf("%w: metric trade count does not match simulation", ErrInvalidBacktestResult)
	}
	if strings.TrimSpace(simulation.RunID) != simulation.RunID {
		return fmt.Errorf("%w: canonical run ID is required", ErrInvalidBacktestResult)
	}

	tradingPolicy, err := json.Marshal(simulation.TradingCosts)
	if err != nil {
		return err
	}
	carryPolicy, err := json.Marshal(simulation.CarryCosts)
	if err != nil {
		return err
	}

	var status, manifestJSON string
	err = tx.QueryRow(ctx, `SELECT e.status, r.manifest::text
		FROM cip.backtest_run_events e
		JOIN cip.backtest_runs r ON r.run_id = e.run_id
		WHERE e.run_id = $1 ORDER BY e.event_id DESC LIMIT 1 FOR UPDATE OF r`, simulation.RunID).Scan(&status, &manifestJSON)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrBacktestRunNotFound
	}
	if err != nil {
		return fmt.Errorf("read backtest run state and manifest: %w", err)
	}
	if status != string(backtest.BacktestRunRunning) {
		return fmt.Errorf("%w: run must be running before transactional results can be stored", ErrInvalidBacktestResult)
	}
	manifest, err := decodeBacktestRunManifest([]byte(manifestJSON))
	if err != nil {
		return fmt.Errorf("%w: decode parent manifest: %v", ErrInvalidBacktestResult, err)
	}
	if manifest.RunID != simulation.RunID ||
		manifest.Input.TradingCosts != simulation.TradingCosts ||
		manifest.Input.CarryCosts != simulation.CarryCosts ||
		manifest.Input.Performance != metrics.Policy {
		return fmt.Errorf("%w: result policies or run identity differ from immutable manifest", ErrInvalidBacktestResult)
	}

	if simulation.DatasetFingerprint != "" && simulation.DatasetFingerprint != manifest.Input.Dataset.Fingerprint {
		return fmt.Errorf("%w: result dataset fingerprint differs from immutable run manifest", ErrInvalidBacktestResult)
	}
	// The immutable run manifest is authoritative for result dataset identity.
	// Bind it before hashing so Store and Get reconstruct the same snapshot.
	simulation.DatasetFingerprint = manifest.Input.Dataset.Fingerprint
	snapshot := backtestResultSnapshot{Simulation: simulation, Metrics: metrics}
	fingerprint, err := fingerprintBacktestResult(snapshot)
	if err != nil {
		return fmt.Errorf("%w: fingerprint: %v", ErrInvalidBacktestResult, err)
	}

	_, err = tx.Exec(ctx, `INSERT INTO cip.backtest_run_results
		(run_id, result_schema_version, result_fingerprint, trading_cost_policy, carry_cost_policy)
		VALUES ($1, $2, $3, $4::jsonb, $5::jsonb)`,
		simulation.RunID, backtestResultSchemaVersion, fingerprint, string(tradingPolicy), string(carryPolicy))
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return fmt.Errorf("%w: %s", ErrBacktestResultConflict, simulation.RunID)
		}
		return fmt.Errorf("insert result envelope: %w", err)
	}

	for _, trade := range simulation.Trades {
		payload, marshalErr := json.Marshal(trade)
		if marshalErr != nil {
			return marshalErr
		}
		if _, err = tx.Exec(ctx, `INSERT INTO cip.backtest_trade_records
			(run_id, trade_id, instrument_id, timeframe, side, entry_at, exit_at, gross_pnl, net_pnl, payload)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10::jsonb)`,
			simulation.RunID, trade.TradeID, trade.InstrumentID, trade.Timeframe, string(trade.Side),
			trade.EntryAt, trade.ExitAt, trade.GrossPnL, trade.NetPnL, string(payload)); err != nil {
			return fmt.Errorf("insert trade %s: %w", trade.TradeID, err)
		}
	}
	for i, point := range simulation.Equity {
		if _, err = tx.Exec(ctx, `INSERT INTO cip.backtest_equity_points
			(run_id, point_index, observed_at, cash, equity, open_positions) VALUES ($1,$2,$3,$4,$5,$6)`,
			simulation.RunID, i, point.At, point.Cash, point.Equity, point.OpenPositions); err != nil {
			return fmt.Errorf("insert equity point %d: %w", i, err)
		}
	}
	for _, record := range simulation.CarryRecords {
		payload, marshalErr := json.Marshal(record)
		if marshalErr != nil {
			return marshalErr
		}
		if _, err = tx.Exec(ctx, `INSERT INTO cip.backtest_carry_records
			(run_id, record_id, trade_id, kind, instrument_id, occurred_at, source_id, cost, payload)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9::jsonb)`,
			simulation.RunID, record.ID, record.TradeID, record.Kind, record.InstrumentID, record.At, record.SourceID, record.Cost, string(payload)); err != nil {
			return fmt.Errorf("insert carry record %s: %w", record.ID, err)
		}
	}
	for i, rejection := range simulation.Rejections {
		if _, err = tx.Exec(ctx, `INSERT INTO cip.backtest_order_rejections
			(run_id, rejection_index, candidate_id, occurred_at, reason) VALUES ($1,$2,$3,$4,$5)`,
			simulation.RunID, i, rejection.CandidateID, rejection.At, rejection.Reason); err != nil {
			return fmt.Errorf("insert order rejection %d: %w", i, err)
		}
	}
	metricPayload, err := json.Marshal(metrics)
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO cip.backtest_performance_metrics
		(run_id, policy_id, policy_version, payload) VALUES ($1,$2,$3,$4::jsonb)`,
		simulation.RunID, metrics.Policy.ID, metrics.Policy.Version, string(metricPayload)); err != nil {
		return fmt.Errorf("insert performance metrics: %w", err)
	}
	return nil
}

// Get reconstructs the complete output and verifies its deterministic digest.

// GetWithFingerprint returns the integrity-verified result metrics and the
// immutable result fingerprint stored in the result envelope. Get performs
// the complete reconstruction and digest verification before this value is
// exposed to application services.
func (r *BacktestResultRepository) GetWithFingerprint(ctx context.Context, runID string) (backtest.PortfolioSimulationResult, backtest.PerformanceMetrics, string, error) {
	simulation, metrics, err := r.Get(ctx, runID)
	if err != nil {
		return backtest.PortfolioSimulationResult{}, backtest.PerformanceMetrics{}, "", err
	}
	var fingerprint string
	if err := r.db.QueryRow(ctx, "SELECT result_fingerprint FROM cip.backtest_run_results WHERE run_id=$1", runID).Scan(&fingerprint); err != nil {
		return backtest.PortfolioSimulationResult{}, backtest.PerformanceMetrics{}, "", fmt.Errorf("read verified backtest result fingerprint: %w", err)
	}
	return simulation, metrics, fingerprint, nil
}

func (r *BacktestResultRepository) Get(ctx context.Context, runID string) (backtest.PortfolioSimulationResult, backtest.PerformanceMetrics, error) {
	if r == nil || r.db == nil {
		return backtest.PortfolioSimulationResult{}, backtest.PerformanceMetrics{}, errors.New("backtest result repository is not initialized")
	}
	if strings.TrimSpace(runID) == "" || strings.TrimSpace(runID) != runID {
		return backtest.PortfolioSimulationResult{}, backtest.PerformanceMetrics{}, fmt.Errorf("%w: canonical run ID is required", ErrInvalidBacktestResult)
	}
	var schemaVersion int
	var expectedFingerprint, tradingPolicyJSON, carryPolicyJSON, manifestJSON string
	err := r.db.QueryRow(ctx, `SELECT result.result_schema_version, result.result_fingerprint,
		result.trading_cost_policy::text, result.carry_cost_policy::text, run.manifest::text
		FROM cip.backtest_run_results result
		JOIN cip.backtest_runs run ON run.run_id = result.run_id
		WHERE result.run_id = $1`, runID).Scan(
		&schemaVersion, &expectedFingerprint, &tradingPolicyJSON, &carryPolicyJSON, &manifestJSON,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return backtest.PortfolioSimulationResult{}, backtest.PerformanceMetrics{}, ErrBacktestResultNotFound
	}
	if err != nil {
		return backtest.PortfolioSimulationResult{}, backtest.PerformanceMetrics{}, fmt.Errorf("read result envelope: %w", err)
	}
	if schemaVersion != backtestResultSchemaVersion {
		return backtest.PortfolioSimulationResult{}, backtest.PerformanceMetrics{}, fmt.Errorf("%w: unsupported result schema version %d", ErrInvalidBacktestResult, schemaVersion)
	}

	manifest, err := decodeBacktestRunManifest([]byte(manifestJSON))
	if err != nil {
		return backtest.PortfolioSimulationResult{}, backtest.PerformanceMetrics{}, fmt.Errorf("%w: decode parent run manifest: %v", ErrInvalidBacktestResult, err)
	}
	if manifest.RunID != runID || manifest.Input.Dataset.Fingerprint == "" {
		return backtest.PortfolioSimulationResult{}, backtest.PerformanceMetrics{}, fmt.Errorf("%w: parent run dataset identity is missing or mismatched", ErrInvalidBacktestResult)
	}

	simulation := backtest.PortfolioSimulationResult{
		RunID: runID, DatasetFingerprint: manifest.Input.Dataset.Fingerprint,
		Trades: []backtest.TradeRecord{}, Equity: []backtest.PortfolioEquityPoint{},
		CarryRecords: []backtest.PortfolioCarryRecord{}, Rejections: []backtest.PortfolioOrderRejection{},
	}
	if err := json.Unmarshal([]byte(tradingPolicyJSON), &simulation.TradingCosts); err != nil {
		return simulation, backtest.PerformanceMetrics{}, err
	}
	if err := json.Unmarshal([]byte(carryPolicyJSON), &simulation.CarryCosts); err != nil {
		return simulation, backtest.PerformanceMetrics{}, err
	}

	rows, err := r.db.Query(ctx, "SELECT payload::text FROM cip.backtest_trade_records WHERE run_id=$1 ORDER BY trade_id", runID)
	if err != nil {
		return simulation, backtest.PerformanceMetrics{}, err
	}
	for rows.Next() {
		var payload string
		var item backtest.TradeRecord
		if err := rows.Scan(&payload); err != nil {
			rows.Close()
			return simulation, backtest.PerformanceMetrics{}, err
		}
		if err := strictJSON([]byte(payload), &item); err != nil {
			rows.Close()
			return simulation, backtest.PerformanceMetrics{}, err
		}
		simulation.Trades = append(simulation.Trades, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return simulation, backtest.PerformanceMetrics{}, err
	}
	rows.Close()

	rows, err = r.db.Query(ctx, "SELECT observed_at, cash, equity, open_positions FROM cip.backtest_equity_points WHERE run_id=$1 ORDER BY point_index", runID)
	if err != nil {
		return simulation, backtest.PerformanceMetrics{}, err
	}
	for rows.Next() {
		var item backtest.PortfolioEquityPoint
		if err := rows.Scan(&item.At, &item.Cash, &item.Equity, &item.OpenPositions); err != nil {
			rows.Close()
			return simulation, backtest.PerformanceMetrics{}, err
		}
		item.At = item.At.UTC()
		simulation.Equity = append(simulation.Equity, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return simulation, backtest.PerformanceMetrics{}, err
	}
	rows.Close()

	rows, err = r.db.Query(ctx, "SELECT payload::text FROM cip.backtest_carry_records WHERE run_id=$1 ORDER BY occurred_at, record_id", runID)
	if err != nil {
		return simulation, backtest.PerformanceMetrics{}, err
	}
	for rows.Next() {
		var payload string
		var item backtest.PortfolioCarryRecord
		if err := rows.Scan(&payload); err != nil {
			rows.Close()
			return simulation, backtest.PerformanceMetrics{}, err
		}
		if err := strictJSON([]byte(payload), &item); err != nil {
			rows.Close()
			return simulation, backtest.PerformanceMetrics{}, err
		}
		item.At = item.At.UTC()
		simulation.CarryRecords = append(simulation.CarryRecords, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return simulation, backtest.PerformanceMetrics{}, err
	}
	rows.Close()

	rows, err = r.db.Query(ctx, "SELECT candidate_id, occurred_at, reason FROM cip.backtest_order_rejections WHERE run_id=$1 ORDER BY rejection_index", runID)
	if err != nil {
		return simulation, backtest.PerformanceMetrics{}, err
	}
	for rows.Next() {
		var item backtest.PortfolioOrderRejection
		if err := rows.Scan(&item.CandidateID, &item.At, &item.Reason); err != nil {
			rows.Close()
			return simulation, backtest.PerformanceMetrics{}, err
		}
		item.At = item.At.UTC()
		simulation.Rejections = append(simulation.Rejections, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return simulation, backtest.PerformanceMetrics{}, err
	}
	rows.Close()

	var metricJSON string
	if err := r.db.QueryRow(ctx, "SELECT payload::text FROM cip.backtest_performance_metrics WHERE run_id=$1", runID).Scan(&metricJSON); err != nil {
		return simulation, backtest.PerformanceMetrics{}, err
	}
	var metrics backtest.PerformanceMetrics
	if err := strictJSON([]byte(metricJSON), &metrics); err != nil {
		return simulation, metrics, err
	}

	if err := simulation.Validate(); err != nil {
		return simulation, metrics, fmt.Errorf("%w: reconstructed simulation: %v", ErrInvalidBacktestResult, err)
	}
	if err := metrics.Policy.Validate(); err != nil {
		return simulation, metrics, fmt.Errorf("%w: reconstructed metrics: %v", ErrInvalidBacktestResult, err)
	}
	snapshot := backtestResultSnapshot{Simulation: simulation, Metrics: metrics}
	actualFingerprint, err := fingerprintBacktestResult(snapshot)
	if err != nil {
		return simulation, metrics, err
	}
	if actualFingerprint != expectedFingerprint {
		return simulation, metrics, fmt.Errorf("%w: result fingerprint mismatch", ErrInvalidBacktestResult)
	}
	return simulation, metrics, nil
}

func fingerprintBacktestResult(snapshot backtestResultSnapshot) (string, error) {
	// Database reads use stable key order; normalize order-insensitive ledgers
	// before hashing so persistence order cannot change the logical digest.
	snapshot.Simulation.Trades = append([]backtest.TradeRecord(nil), snapshot.Simulation.Trades...)
	sort.Slice(snapshot.Simulation.Trades, func(i, j int) bool {
		return snapshot.Simulation.Trades[i].TradeID < snapshot.Simulation.Trades[j].TradeID
	})
	snapshot.Simulation.CarryRecords = append([]backtest.PortfolioCarryRecord(nil), snapshot.Simulation.CarryRecords...)
	sort.Slice(snapshot.Simulation.CarryRecords, func(i, j int) bool {
		return snapshot.Simulation.CarryRecords[i].ID < snapshot.Simulation.CarryRecords[j].ID
	})
	payload, err := json.Marshal(snapshot)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:]), nil
}

func strictJSON(payload []byte, target any) error {
	decoder := json.NewDecoder(strings.NewReader(string(payload)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return errors.New("JSON payload contains multiple values")
		}
		return err
	}
	return nil
}
