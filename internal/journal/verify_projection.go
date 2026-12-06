package journal

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"

	"github.com/golang-migrate/migrate/v4"
	migratesqlite "github.com/golang-migrate/migrate/v4/database/sqlite"
	"github.com/golang-migrate/migrate/v4/source/iofs"
)

// Use the shipped migrations and ordinary projector on a single private
// in-memory SQLite connection. No validation file is created in the ledger.
func newValidationProjection(migrationsFS fs.FS) (*sql.DB, func(), error) {
	if migrationsFS == nil {
		return nil, nil, fmt.Errorf("validate journal: migrations filesystem is required")
	}
	source, err := iofs.New(migrationsFS, ".")
	if err != nil {
		return nil, nil, fmt.Errorf("validate journal: open migrations: %w", err)
	}
	conn, err := sql.Open("sqlite", ":memory:?_pragma=foreign_keys(1)")
	if err != nil {
		_ = source.Close()
		return nil, nil, fmt.Errorf("validate journal: open in-memory projection: %w", err)
	}
	conn.SetMaxOpenConns(1)
	driver, err := migratesqlite.WithInstance(conn, &migratesqlite.Config{})
	if err != nil {
		_ = source.Close()
		_ = conn.Close()
		return nil, nil, fmt.Errorf("validate journal: create migration driver: %w", err)
	}
	migrator, err := migrate.NewWithInstance("iofs", source, "sqlite", driver)
	if err != nil {
		_ = source.Close()
		_ = conn.Close()
		return nil, nil, fmt.Errorf("validate journal: create migrator: %w", err)
	}
	cleanup := func() { _, _ = migrator.Close() }
	if err := migrator.Up(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		cleanup()
		return nil, nil, fmt.Errorf("validate journal: migrate in-memory projection: %w", err)
	}
	return conn, cleanup, nil
}
