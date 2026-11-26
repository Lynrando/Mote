package db

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"

	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
)

//go:embed migrations/sqlite/*.sql migrations/postgres/*.sql
var migrationsFS embed.FS

// MigrationFS returns the embedded migrations filesystem for the specified dialect ("sqlite" or "postgres").
func MigrationFS(dialect Dialect) (fs.FS, error) {
	switch dialect {
	case DialectSQLite:
		return fs.Sub(migrationsFS, "migrations/sqlite")
	case DialectPostgres:
		return fs.Sub(migrationsFS, "migrations/postgres")
	default:
		return nil, fmt.Errorf("unsupported migration dialect %q", dialect)
	}
}

// RunMigrations applies all embedded goose migrations for the given dialect.
// For PostgreSQL, goose.WithSessionLocker is attached to serialize concurrent startups.
// For SQLite, WithSessionLocker is intentionally omitted.
func RunMigrations(ctx context.Context, sqlDB *sql.DB, dialect Dialect) error {
	subFS, err := MigrationFS(dialect)
	if err != nil {
		return err
	}

	var (
		gooseDialect goose.Dialect
		opts         []goose.ProviderOption
	)
	switch dialect {
	case DialectSQLite:
		gooseDialect = goose.DialectSQLite3
	case DialectPostgres:
		gooseDialect = goose.DialectPostgres
		locker, err := lock.NewPostgresSessionLocker()
		if err != nil {
			return fmt.Errorf("create postgres migration session locker: %w", err)
		}
		opts = append(opts, goose.WithSessionLocker(locker))
	default:
		return fmt.Errorf("unsupported migration dialect %q", dialect)
	}

	provider, err := goose.NewProvider(gooseDialect, sqlDB, subFS, opts...)
	if err != nil {
		return fmt.Errorf("create goose provider (%s): %w", dialect, err)
	}
	if _, err := provider.Up(ctx); err != nil {
		return fmt.Errorf("apply goose migrations (%s): %w", dialect, err)
	}
	return nil
}
