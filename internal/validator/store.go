package validator

import (
	"context"
	"database/sql"
	json "encoding/json/v2"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/nnutter/commitstack"

	_ "modernc.org/sqlite"

	"github.com/nnutter/tillit/internal/config"
)

type statedb struct {
	*sql.DB
}

func openState(ctx context.Context, gitDir string) (statedb, error) {
	dir := filepath.Join(gitDir, "tillit")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return statedb{}, err
	}
	path := filepath.Join(dir, "state.db")
	if err := privateStateFile(path); err != nil {
		return statedb{}, err
	}
	u := url.URL{Scheme: "file", Path: path, RawQuery: "_pragma=busy_timeout(5000)&_txlock=immediate"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return statedb{}, err
	}
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return statedb{}, err
	}
	return statedb{DB: db}, nil
}

// Validation output can contain secrets. Restrict existing Tillit databases
// as well as newly created ones before writing evidence.
func privateStateFile(path string) error {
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

func ensureBranchValidation(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	_, err = tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS branch_validation (
		commit_hash TEXT NOT NULL, input TEXT NOT NULL, state TEXT NOT NULL, error TEXT NOT NULL,
		evidence TEXT NOT NULL DEFAULT '', change_id TEXT NOT NULL DEFAULT '', patch_hash TEXT NOT NULL DEFAULT '',
		stack_key TEXT NOT NULL DEFAULT '', completed_at INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (commit_hash, input)
	)`)
	if err != nil {
		return err
	}
	if err := migrateBranchValidation(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

func migrateBranchValidation(ctx context.Context, tx *sql.Tx) error {
	columns := []struct {
		name, definition string
	}{
		{"evidence", "TEXT NOT NULL DEFAULT ''"},
		{"change_id", "TEXT NOT NULL DEFAULT ''"},
		{"patch_hash", "TEXT NOT NULL DEFAULT ''"},
		{"stack_key", "TEXT NOT NULL DEFAULT ''"},
		{"completed_at", "INTEGER NOT NULL DEFAULT 0"},
	}
	for _, column := range columns {
		exists, err := branchValidationColumn(ctx, tx, column.name)
		if err != nil {
			return err
		}
		if !exists {
			_, err := tx.ExecContext(ctx, `ALTER TABLE branch_validation ADD COLUMN `+column.name+" "+column.definition)
			if err != nil {
				return err
			}
		}
	}
	return nil
}

type validationQuerier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func branchValidationColumn(ctx context.Context, db validationQuerier, name string) (bool, error) {
	var exists bool
	err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pragma_table_info('branch_validation') WHERE name = ?)`, name).Scan(&exists)
	return exists, err
}

func recordBranchOutcome(ctx context.Context, db *sql.DB, key string, stack commitstack.Stack, outcome BranchOutcome) error {
	var raw string
	if outcome.Evidence != nil {
		data, err := json.Marshal(outcome.Evidence)
		if err != nil {
			return err
		}
		raw = string(data)
	}
	var completedAt int64
	if isCachedState(outcome.State) {
		completedAt = time.Now().UnixNano()
	}
	// Keep the last completed identities available for status while the
	// current attempt is running or has encountered an infrastructure error.
	_, err := db.ExecContext(ctx, `
		INSERT INTO branch_validation (commit_hash, input, state, error, evidence, change_id, patch_hash, stack_key, completed_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (commit_hash, input) DO UPDATE SET
			state = excluded.state, error = excluded.error, evidence = excluded.evidence,
			change_id = CASE WHEN excluded.completed_at = 0 THEN branch_validation.change_id ELSE excluded.change_id END,
			patch_hash = CASE WHEN excluded.completed_at = 0 THEN branch_validation.patch_hash ELSE excluded.patch_hash END,
			stack_key = CASE WHEN excluded.completed_at = 0 THEN branch_validation.stack_key ELSE excluded.stack_key END,
			completed_at = CASE WHEN excluded.completed_at = 0 OR branch_validation.state = excluded.state
				THEN branch_validation.completed_at ELSE excluded.completed_at END
	`, stack.Tip, key, outcome.State, outcome.Error, raw, stack.ChangeID, stack.PatchHash, stack.Key, completedAt)
	return err
}

func clearRunningOutcome(ctx context.Context, db *sql.DB, key, hash string) error {
	_, err := db.ExecContext(ctx, `
		DELETE FROM branch_validation
		WHERE commit_hash = ? AND input = ? AND state = 'running'
	`, hash, key)
	return err
}

type validationStore struct {
	db            *sql.DB
	hasEvidence   bool
	hasIdentities bool
}

func readValidationStore(ctx context.Context, db *sql.DB, includeEvidence bool) (validationStore, error) {
	store := validationStore{db: db}
	if db == nil {
		return store, nil
	}
	var err error
	store.hasIdentities, err = branchValidationColumn(ctx, db, "stack_key")
	if err != nil {
		return store, err
	}
	if includeEvidence {
		store.hasEvidence, err = branchValidationColumn(ctx, db, "evidence")
	}
	return store, err
}

type validationRun struct {
	tip, state, failure, evidence string
	changeID, patchHash, stackKey string
}

func readValidationRun(ctx context.Context, store validationStore, stack commitstack.Stack, key string, triggers []config.Trigger) (validationRun, error) {
	if !store.hasIdentities {
		return scanValidationRun(store.db.QueryRowContext(ctx, `
			SELECT commit_hash, state, error, `+evidenceExpr(store)+`, '', '', ''
			FROM branch_validation WHERE input = ? AND commit_hash = ?
		`, key, stack.Tip))
	}
	change := slices.Contains(triggers, config.TriggerChange)
	code := slices.Contains(triggers, config.TriggerCode)
	commits := slices.Contains(triggers, config.TriggerCommits)
	switch {
	case commits, selectedIdentity(change, stack.ChangeID), selectedIdentity(code, stack.PatchHash):
	default:
		change, code, commits = false, false, true
	}
	return scanValidationRun(store.db.QueryRowContext(ctx, `
		SELECT commit_hash, state, error, `+evidenceExpr(store)+`, change_id, patch_hash, stack_key
		FROM branch_validation
		WHERE input = ?1 AND (
			(commit_hash = ?2 AND (state IN ('retry', 'running', 'error') OR stack_key = ''))
			OR (state IN ('passed', 'failed') AND stack_key <> ''
				AND (NOT ?3 OR change_id = ?4)
				AND (NOT ?5 OR patch_hash = ?6)
				AND (NOT ?7 OR stack_key = ?8))
		)
		ORDER BY (state IN ('retry', 'running', 'error')) DESC, completed_at DESC, rowid DESC
		LIMIT 1
	`, key, stack.Tip, change, stack.ChangeID, code, stack.PatchHash, commits, stack.Key))
}

func comparisonRun(ctx context.Context, store validationStore, stack commitstack.Stack, key string, displayed validationRun) (validationRun, error) {
	if isCachedState(displayed.state) {
		return displayed, nil
	}
	if !store.hasIdentities {
		return validationRun{}, nil
	}
	return scanValidationRun(store.db.QueryRowContext(ctx, `
		SELECT commit_hash, state, error, '', change_id, patch_hash, stack_key
		FROM branch_validation
		WHERE input = ?1 AND completed_at > 0 AND (
			(stack_key <> '' AND stack_key = ?2)
			OR (change_id <> '' AND change_id = ?3)
			OR (patch_hash <> '' AND patch_hash = ?4)
		)
		ORDER BY completed_at DESC, rowid DESC
		LIMIT 1
	`, key, stack.Key, stack.ChangeID, stack.PatchHash))
}

func selectedIdentity(selected bool, value string) bool {
	if !selected {
		return false
	}
	return value != ""
}

func evidenceExpr(store validationStore) string {
	if store.hasEvidence {
		return "evidence"
	}
	return "''"
}

func scanValidationRun(row *sql.Row) (validationRun, error) {
	var run validationRun
	err := row.Scan(&run.tip, &run.state, &run.failure, &run.evidence, &run.changeID, &run.patchHash, &run.stackKey)
	if errors.Is(err, sql.ErrNoRows) {
		return run, nil
	}
	return run, err
}

func openExistingState(ctx context.Context, gitDir string) (statedb, bool, error) {
	path := filepath.Join(gitDir, "tillit", "state.db")
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return statedb{}, false, nil
	} else if err != nil {
		return statedb{}, false, err
	}
	db, err := openState(ctx, gitDir)
	if err != nil {
		return statedb{}, false, err
	}
	var exists int
	err = db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type='table' AND name='branch_validation'`).Scan(&exists)
	if err != nil {
		_ = db.Close()
		return statedb{}, false, err
	}
	if exists == 0 {
		_ = db.Close()
		return statedb{}, false, nil
	}
	return db, true, nil
}

func requestValidationRetry(ctx context.Context, db *sql.DB, stack commitstack.Stack, key string) (bool, error) {
	res, err := db.ExecContext(ctx, `
		INSERT INTO branch_validation (commit_hash, input, state, error, change_id, patch_hash, stack_key)
		VALUES (?, ?, 'retry', '', ?, ?, ?)
		ON CONFLICT (commit_hash, input) DO UPDATE SET
			state = excluded.state, error = '', evidence = ''
		WHERE branch_validation.state IN ('passed', 'failed', 'error')
	`, stack.Tip, key, stack.ChangeID, stack.PatchHash, stack.Key)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}
