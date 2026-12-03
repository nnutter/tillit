// Package statedb manages Tillit's per-worktree SQLite state database.
package statedb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

// Path returns the state database path inside a worktree's git dir.
func Path(gitDir string) string {
	return filepath.Join(gitDir, "tillit", "state.db")
}

// Open ensures the state database exists with owner-only permissions and opens
// a read-write SQLite connection configured for concurrent Tillit access.
func Open(ctx context.Context, gitDir string) (*sql.DB, error) {
	path := Path(gitDir)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("create state directory: %w", err)
	}
	if err := ensurePrivateFile(path); err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: path, RawQuery: "_pragma=busy_timeout(5000)&_txlock=immediate"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, fmt.Errorf("open state database: %w", err)
	}
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping state database: %w", err)
	}
	return db, nil
}

// OpenExisting opens a read-write connection only when the state database file
// already exists and contains the named table.
func OpenExisting(ctx context.Context, gitDir, table string) (*sql.DB, bool, error) {
	exists, err := fileExists(Path(gitDir))
	if err != nil {
		return nil, false, err
	}
	if !exists {
		return nil, false, nil
	}
	db, err := Open(ctx, gitDir)
	if err != nil {
		return nil, false, err
	}
	return requireTable(ctx, db, table)
}

// OpenReadOnly opens a read-only connection only when the state database file
// already exists and contains the named table.
func OpenReadOnly(ctx context.Context, gitDir, table string) (*sql.DB, bool, error) {
	path := Path(gitDir)
	exists, err := fileExists(path)
	if err != nil {
		return nil, false, err
	}
	if !exists {
		return nil, false, nil
	}
	u := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro&_pragma=busy_timeout(5000)"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, false, fmt.Errorf("open state database: %w", err)
	}
	return requireTable(ctx, db, table)
}

func requireTable(ctx context.Context, db *sql.DB, table string) (*sql.DB, bool, error) {
	var exists bool
	err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name=?)`, table).Scan(&exists)
	if err != nil {
		_ = db.Close()
		return nil, false, fmt.Errorf("read state schema: %w", err)
	}
	if !exists {
		_ = db.Close()
		return nil, false, nil
	}
	return db, true, nil
}

func fileExists(path string) (bool, error) {
	_, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("stat state database: %w", err)
	}
	return true, nil
}

// State records can contain validation output with secrets. Restrict existing
// Tillit databases as well as newly created ones before writing.
func ensurePrivateFile(path string) error {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if info.Mode().Perm() == 0o600 {
		return nil
	}
	return file.Chmod(0o600)
}
