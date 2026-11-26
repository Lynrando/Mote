package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/Lynrando/Mote/internal/store/db"
)

// Open opens a PostgreSQL pool via pgx/v5/stdlib (MaxOpenConns=20), runs embedded goose
// migrations with PostgreSQL advisory session locking, and ensures instance_meta exists.
func Open(ctx context.Context, dsn string) (*db.SQLStore, error) {
	pool, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, fmt.Errorf("open postgres: %w", err)
	}
	pool.SetMaxOpenConns(20)
	pool.SetMaxIdleConns(5)
	pool.SetConnMaxLifetime(30 * time.Minute)

	if err := pool.PingContext(ctx); err != nil {
		_ = pool.Close()
		return nil, fmt.Errorf("ping postgres: %w", err)
	}

	if err := db.RunMigrations(ctx, pool, db.DialectPostgres); err != nil {
		_ = pool.Close()
		return nil, err
	}

	store := db.NewSQLStore(pool, pool, db.DialectPostgres)
	if _, err := store.EnsureInstanceMeta(ctx, time.Now().UnixMilli()); err != nil {
		_ = store.Close()
		return nil, fmt.Errorf("ensure instance_meta: %w", err)
	}
	return store, nil
}
