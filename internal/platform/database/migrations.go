package database

import (
	"context"
	"crypto/sha256"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.up.sql
var migrationFiles embed.FS

const migrationLockID int64 = 0x4349504D494752

type migration struct {
	version  int64
	name     string
	filename string
	contents []byte
	checksum [32]byte
}

// ApplyMigrations applies pending embedded SQL migrations in version order.
// It serializes concurrent runners and rejects edits to already-applied migrations.
func ApplyMigrations(ctx context.Context, pool *pgxpool.Pool) error {
	if pool == nil {
		return errors.New("database pool is required")
	}

	conn, err := pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("acquire migration connection: %w", err)
	}
	defer conn.Release()

	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", migrationLockID); err != nil {
		return fmt.Errorf("acquire migration lock: %w", err)
	}
	defer func() {
		unlockCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_, _ = conn.Exec(unlockCtx, "SELECT pg_advisory_unlock($1)", migrationLockID)
	}()

	if _, err := conn.Exec(ctx, "CREATE SCHEMA IF NOT EXISTS cip"); err != nil {
		return fmt.Errorf("ensure cip schema: %w", err)
	}
	if _, err := conn.Exec(ctx, `CREATE TABLE IF NOT EXISTS cip.schema_migrations (
		version BIGINT PRIMARY KEY,
		name TEXT NOT NULL,
		checksum BYTEA NOT NULL,
		applied_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`); err != nil {
		return fmt.Errorf("create migration ledger: %w", err)
	}

	migrations, err := loadMigrations()
	if err != nil {
		return err
	}

	rows, err := conn.Query(ctx, "SELECT version, name, checksum FROM cip.schema_migrations")
	if err != nil {
		return fmt.Errorf("read migration ledger: %w", err)
	}
	applied := make(map[int64]struct {
		name     string
		checksum []byte
	})
	for rows.Next() {
		var version int64
		var name string
		var checksum []byte
		if err := rows.Scan(&version, &name, &checksum); err != nil {
			rows.Close()
			return fmt.Errorf("scan migration ledger: %w", err)
		}
		applied[version] = struct {
			name     string
			checksum []byte
		}{name: name, checksum: checksum}
	}
	rowsErr := rows.Err()
	rows.Close()
	if rowsErr != nil {
		return fmt.Errorf("iterate migration ledger: %w", rowsErr)
	}

	for _, item := range migrations {
		if previous, ok := applied[item.version]; ok {
			if previous.name != item.name || !equalBytes(previous.checksum, item.checksum[:]) {
				return fmt.Errorf("applied migration %06d has changed; restore the original migration file", item.version)
			}
			continue
		}

		tx, err := conn.Begin(ctx)
		if err != nil {
			return fmt.Errorf("begin migration %06d: %w", item.version, err)
		}
		if _, err := tx.Exec(ctx, string(item.contents)); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("execute migration %06d: %w", item.version, err)
		}
		if _, err := tx.Exec(ctx,
			"INSERT INTO cip.schema_migrations (version, name, checksum) VALUES ($1, $2, $3)",
			item.version, item.name, item.checksum[:],
		); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("record migration %06d: %w", item.version, err)
		}
		if err := tx.Commit(ctx); err != nil {
			return fmt.Errorf("commit migration %06d: %w", item.version, err)
		}
	}
	return nil
}

func loadMigrations() ([]migration, error) {
	entries, err := fs.ReadDir(migrationFiles, "migrations")
	if err != nil {
		return nil, fmt.Errorf("read embedded migrations: %w", err)
	}

	result := make([]migration, 0, len(entries))
	seen := make(map[int64]struct{})
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".up.sql") {
			continue
		}
		filename := entry.Name()
		parts := strings.SplitN(strings.TrimSuffix(filename, ".up.sql"), "_", 2)
		if len(parts) != 2 || len(parts[0]) != 6 || parts[1] == "" {
			return nil, fmt.Errorf("invalid migration filename %q; expected 000001_description.up.sql", filename)
		}
		version, err := strconv.ParseInt(parts[0], 10, 64)
		if err != nil || version < 1 {
			return nil, fmt.Errorf("invalid migration version in %q", filename)
		}
		if _, exists := seen[version]; exists {
			return nil, fmt.Errorf("duplicate migration version %06d", version)
		}
		seen[version] = struct{}{}

		contents, err := migrationFiles.ReadFile("migrations/" + filename)
		if err != nil {
			return nil, fmt.Errorf("read migration %q: %w", filename, err)
		}
		result = append(result, migration{
			version: version, name: parts[1], filename: filename,
			contents: contents, checksum: sha256.Sum256(contents),
		})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].version < result[j].version })
	for i := 1; i < len(result); i++ {
		if result[i].version <= result[i-1].version {
			return nil, fmt.Errorf("migration versions must be strictly increasing")
		}
	}
	return result, nil
}

func equalBytes(left, right []byte) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}
