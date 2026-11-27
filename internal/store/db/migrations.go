package db

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"

	"github.com/pressly/goose/v3"
)

//go:embed migrations/sqlite/*.sql
var migrationsFS embed.FS

// MigrationFS returns the embedded SQLite migrations filesystem.
func MigrationFS() (fs.FS, error) {
	return fs.Sub(migrationsFS, "migrations/sqlite")
}

// RunMigrations applies all embedded SQLite goose migrations on the writer database pool.
func RunMigrations(ctx context.Context, sqlDB *sql.DB) error {
	subFS, err := MigrationFS()
	if err != nil {
		return err
	}
	provider, err := goose.NewProvider(goose.DialectSQLite3, sqlDB, subFS)
	if err != nil {
		return fmt.Errorf("create goose provider (sqlite): %w", err)
	}
	if _, err := provider.Up(ctx); err != nil {
		return fmt.Errorf("apply goose migrations (sqlite): %w", err)
	}
	return nil
}
