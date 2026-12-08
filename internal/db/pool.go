// Package db owns every database access path. SQL lives in queries/*.sql and is
// addressed by name; there is no ORM.
package db

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/ostenloo/corpoethics/migrations"
)

// DB is a pgx pool plus the named-query registry.
type DB struct {
	Pool *pgxpool.Pool
	q    *queries
}

// Open connects, verifies the connection, and loads the query registry.
func Open(ctx context.Context, url string) (*DB, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("parse DATABASE_URL: %w", err)
	}
	cfg.MaxConns = 16
	cfg.MinConns = 2
	cfg.MaxConnLifetime = time.Hour
	cfg.MaxConnIdleTime = 15 * time.Minute

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("connect: %w", err)
	}
	pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := pool.Ping(pingCtx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping: %w", err)
	}
	q, err := loadQueries()
	if err != nil {
		pool.Close()
		return nil, err
	}
	return &DB{Pool: pool, q: q}, nil
}

// Close releases the pool.
func (d *DB) Close() { d.Pool.Close() }

// Migrate brings the schema up to date. The API runs this at startup behind
// MIGRATE_ON_START; `ce migrate` runs it on demand.
func Migrate(ctx context.Context, url string) error {
	goose.SetBaseFS(migrations.FS)
	goose.SetLogger(goose.NopLogger())
	if err := goose.SetDialect("postgres"); err != nil {
		return err
	}
	sqlDB, err := openStdlib(url)
	if err != nil {
		return fmt.Errorf("open for migrate: %w", err)
	}
	defer sqlDB.Close()
	if err := goose.UpContext(ctx, sqlDB, "."); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	return nil
}

// openStdlib gives goose a database/sql handle over the pgx driver.
func openStdlib(url string) (*sql.DB, error) {
	cfg, err := pgx.ParseConfig(url)
	if err != nil {
		return nil, err
	}
	return stdlib.OpenDB(*cfg), nil
}

// MigrationVersion reports the applied schema version.
func MigrationVersion(ctx context.Context, url string) (int64, error) {
	goose.SetBaseFS(migrations.FS)
	if err := goose.SetDialect("postgres"); err != nil {
		return 0, err
	}
	sqlDB, err := openStdlib(url)
	if err != nil {
		return 0, err
	}
	defer sqlDB.Close()
	return goose.GetDBVersionContext(ctx, sqlDB)
}
