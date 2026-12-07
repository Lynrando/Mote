package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/Lynrando/Mote/internal/store/db"
)

// BuildWriterDSN constructs the SQLite writer pool DSN with WAL, busy_timeout, NORMAL sync, FK ON,
// tuned cache/mmap/temp_store/wal_autocheckpoint pragmas, and _txlock=immediate.
func BuildWriterDSN(dbPath string) string {
	base := normalizeSQLitePath(dbPath)
	q := url.Values{}
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "synchronous(NORMAL)")
	q.Add("_pragma", "foreign_keys(ON)")
	q.Add("_pragma", "cache_size(-65536)")
	q.Add("_pragma", "mmap_size(268435456)")
	q.Add("_pragma", "temp_store(MEMORY)")
	q.Add("_pragma", "wal_autocheckpoint(4000)")
	q.Set("_txlock", "immediate")
	return appendQuery(base, q.Encode())
}

// BuildReaderDSN constructs the SQLite read-only pool DSN with mode=ro, busy_timeout,
// tuned cache/mmap/temp_store pragmas, and query_only(ON), explicitly WITHOUT _txlock=immediate.
func BuildReaderDSN(dbPath string) string {
	base := normalizeSQLitePath(dbPath)
	q := url.Values{}
	q.Set("mode", "ro")
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "cache_size(-32768)")
	q.Add("_pragma", "mmap_size(268435456)")
	q.Add("_pragma", "temp_store(MEMORY)")
	q.Add("_pragma", "query_only(ON)")
	return appendQuery(base, q.Encode())
}

// Open initializes SQLite in strict order:
// 1. Writer Pool (MaxOpenConns=1, WAL, _txlock=immediate) -> auto-create DB, enable WAL, run goose migrations.
// 2. Reader Pool (MaxOpenConns=4, mode=ro, busy_timeout=5000, NO _txlock=immediate).
// 3. Ensure built-in global Tags property (SYS_PROP_TAGS_ID) exists.
func Open(ctx context.Context, dsnPath string) (*db.SQLStore, error) {
	if !strings.HasPrefix(dsnPath, "file:") && dsnPath != ":memory:" {
		if dir := filepath.Dir(dsnPath); dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, fmt.Errorf("create sqlite data dir %q: %w", dir, err)
			}
		}
	}

	writerDSN := BuildWriterDSN(dsnPath)
	writer, err := sql.Open("sqlite", writerDSN)
	if err != nil {
		return nil, fmt.Errorf("open sqlite writer: %w", err)
	}
	writer.SetMaxOpenConns(1)
	writer.SetMaxIdleConns(1)
	writer.SetConnMaxLifetime(0)

	if err := writer.PingContext(ctx); err != nil {
		_ = writer.Close()
		return nil, fmt.Errorf("ping sqlite writer: %w", err)
	}

	// Ensure WAL mode is active before running migrations or opening the reader pool.
	var journalMode string
	if err := writer.QueryRowContext(ctx, "PRAGMA journal_mode=WAL;").Scan(&journalMode); err != nil {
		_ = writer.Close()
		return nil, fmt.Errorf("enable sqlite WAL: %w", err)
	}

	if err := db.RunMigrations(ctx, writer); err != nil {
		_ = writer.Close()
		return nil, err
	}

	readerDSN := BuildReaderDSN(dsnPath)
	reader, err := sql.Open("sqlite", readerDSN)
	if err != nil {
		_ = writer.Close()
		return nil, fmt.Errorf("open sqlite reader: %w", err)
	}
	reader.SetMaxOpenConns(4)
	reader.SetMaxIdleConns(4)
	reader.SetConnMaxLifetime(0)

	if err := reader.PingContext(ctx); err != nil {
		_ = reader.Close()
		_ = writer.Close()
		return nil, fmt.Errorf("ping sqlite reader: %w", err)
	}

	store := db.NewSQLStore(writer, reader)
	nowMs := time.Now().UnixMilli()
	if err := store.EnsureBuiltinTagsProperty(ctx, nowMs); err != nil {
		_ = store.Close()
		return nil, fmt.Errorf("ensure builtin tags property: %w", err)
	}
	return store, nil
}

func normalizeSQLitePath(p string) string {
	if strings.HasPrefix(p, "file:") {
		return p
	}
	return "file:" + p
}

func appendQuery(base, encoded string) string {
	if strings.Contains(base, "?") {
		return base + "&" + encoded
	}
	return base + "?" + encoded
}
