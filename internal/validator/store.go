package validator

import (
	"context"
	"database/sql"
	json "encoding/json/v2"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/nnutter/commitstack"

	"github.com/nnutter/tillit/internal/config"
	"github.com/nnutter/tillit/internal/statedb"
)

type stateDB struct {
	*sql.DB
}

func openState(ctx context.Context, gitDir string) (stateDB, error) {
	db, err := statedb.Open(ctx, gitDir)
	if err != nil {
		return stateDB{}, err
	}
	return stateDB{DB: db}, nil
}

func ensureBranchValidation(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	_, err = tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS branch_validation (
		commit_hash TEXT NOT NULL, input TEXT NOT NULL, tier INTEGER NOT NULL DEFAULT 1, state TEXT NOT NULL, error TEXT NOT NULL,
		evidence TEXT NOT NULL DEFAULT '', change_id TEXT NOT NULL DEFAULT '', patch_hash TEXT NOT NULL DEFAULT '',
		message_hash TEXT NOT NULL DEFAULT '', stack_key TEXT NOT NULL DEFAULT '', completed_at INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (commit_hash, input, tier)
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
	hasTier, err := branchValidationColumn(ctx, tx, "tier")
	if err != nil {
		return err
	}
	if !hasTier {
		return rebuildBranchValidationWithTier(ctx, tx)
	}
	columns := []struct {
		name, definition string
	}{
		{"evidence", "TEXT NOT NULL DEFAULT ''"},
		{"change_id", "TEXT NOT NULL DEFAULT ''"},
		{"patch_hash", "TEXT NOT NULL DEFAULT ''"},
		{"message_hash", "TEXT NOT NULL DEFAULT ''"},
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

func rebuildBranchValidationWithTier(ctx context.Context, tx *sql.Tx) error {
	existing, err := branchValidationColumns(ctx, tx)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `CREATE TABLE branch_validation_tiered (
		commit_hash TEXT NOT NULL, input TEXT NOT NULL, tier INTEGER NOT NULL DEFAULT 1, state TEXT NOT NULL, error TEXT NOT NULL,
		evidence TEXT NOT NULL DEFAULT '', change_id TEXT NOT NULL DEFAULT '', patch_hash TEXT NOT NULL DEFAULT '',
		message_hash TEXT NOT NULL DEFAULT '', stack_key TEXT NOT NULL DEFAULT '', completed_at INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (commit_hash, input, tier)
	)`)
	if err != nil {
		return err
	}
	selectColumns := []string{
		"commit_hash",
		"input",
		"1",
		"state",
		"error",
		columnOrDefault(existing, "evidence", "''"),
		columnOrDefault(existing, "change_id", "''"),
		columnOrDefault(existing, "patch_hash", "''"),
		columnOrDefault(existing, "message_hash", "''"),
		columnOrDefault(existing, "stack_key", "''"),
		columnOrDefault(existing, "completed_at", "0"),
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO branch_validation_tiered
		(commit_hash, input, tier, state, error, evidence, change_id, patch_hash, message_hash, stack_key, completed_at)
		SELECT `+strings.Join(selectColumns, ", ")+` FROM branch_validation ORDER BY rowid`)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DROP TABLE branch_validation`); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `ALTER TABLE branch_validation_tiered RENAME TO branch_validation`)
	return err
}

func branchValidationColumns(ctx context.Context, tx *sql.Tx) (map[string]bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT name FROM pragma_table_info('branch_validation')`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	columns := make(map[string]bool)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		columns[name] = true
	}
	return columns, rows.Err()
}

func columnOrDefault(existing map[string]bool, name, fallback string) string {
	if existing[name] {
		return name
	}
	return fallback
}

type validationQuerier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func branchValidationColumn(ctx context.Context, db validationQuerier, name string) (bool, error) {
	var exists bool
	err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pragma_table_info('branch_validation') WHERE name = ?)`, name).Scan(&exists)
	return exists, err
}

func recordBranchOutcome(ctx context.Context, db *sql.DB, key string, tier config.Tier, stack commitstack.Stack, state State, failure string, evidence *Evidence) (bool, error) {
	var raw string
	if evidence != nil {
		data, err := json.Marshal(evidence)
		if err != nil {
			return false, err
		}
		raw = string(data)
	}
	var completedAt int64
	if state.Cached() {
		completedAt = time.Now().UnixNano()
	}
	// Keep the last completed identities available for status while the
	// current attempt is running or has encountered an infrastructure error.
	// A skip entered while a worker is active takes precedence over its result.
	result, err := db.ExecContext(ctx, `
		INSERT INTO branch_validation (commit_hash, input, tier, state, error, evidence, change_id, patch_hash, message_hash, stack_key, completed_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (commit_hash, input, tier) DO UPDATE SET
			state = excluded.state, error = excluded.error, evidence = excluded.evidence,
			change_id = CASE WHEN excluded.completed_at = 0 THEN branch_validation.change_id ELSE excluded.change_id END,
			patch_hash = CASE WHEN excluded.completed_at = 0 THEN branch_validation.patch_hash ELSE excluded.patch_hash END,
			message_hash = CASE WHEN excluded.completed_at = 0 THEN branch_validation.message_hash ELSE excluded.message_hash END,
			stack_key = CASE WHEN excluded.completed_at = 0 THEN branch_validation.stack_key ELSE excluded.stack_key END,
			completed_at = CASE WHEN excluded.state = 'skipped' THEN excluded.completed_at
				WHEN excluded.completed_at = 0 OR branch_validation.state = excluded.state
				THEN branch_validation.completed_at ELSE excluded.completed_at END
		WHERE excluded.state = 'skipped' OR branch_validation.state <> 'skipped'
	`, stack.Tip, key, int(tier), state.String(), failure, raw, stack.ChangeID, stack.PatchHash, stack.MessageHash, stack.Key, completedAt)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n > 0, err
}

func clearRunningOutcome(ctx context.Context, db *sql.DB, key string, tier config.Tier, hash string) error {
	_, err := db.ExecContext(ctx, `
		DELETE FROM branch_validation
		WHERE commit_hash = ? AND input = ? AND tier = ? AND state = 'running'
	`, hash, key, int(tier))
	return err
}

type validationStore struct {
	db             validationQuerier
	hasEvidence    bool
	hasIdentities  bool
	hasMessageHash bool
	hasTier        bool
}

func (s validationStore) needsMigration() bool {
	if !s.hasIdentities {
		return true
	}
	if !s.hasMessageHash {
		return true
	}
	return !s.hasTier
}

func readValidationStore(ctx context.Context, db validationQuerier, includeEvidence bool) (validationStore, error) {
	store := validationStore{db: db}
	if db == nil {
		return store, nil
	}
	var err error
	store.hasTier, err = branchValidationColumn(ctx, db, "tier")
	if err != nil {
		return store, err
	}
	store.hasIdentities, err = branchValidationColumn(ctx, db, "stack_key")
	if err != nil {
		return store, err
	}
	if store.hasIdentities {
		store.hasMessageHash, err = branchValidationColumn(ctx, db, "message_hash")
		if err != nil {
			return store, err
		}
	}
	if includeEvidence {
		store.hasEvidence, err = branchValidationColumn(ctx, db, "evidence")
	}
	return store, err
}

type validationRun struct {
	tip, failure, evidence                     string
	state                                      State
	changeID, patchHash, messageHash, stackKey string
}

func readValidationRun(ctx context.Context, store validationStore, stack commitstack.Stack, key string, tier config.Tier, triggers []config.Trigger) (validationRun, error) {
	if !store.hasTier {
		return readLegacyValidationRun(ctx, store, stack, key, tier, triggers)
	}
	change := slices.Contains(triggers, config.TriggerChange)
	code := slices.Contains(triggers, config.TriggerCode)
	commits := slices.Contains(triggers, config.TriggerCommits)
	switch {
	case commits, selectedIdentity(change, stack.ChangeID), selectedIdentity(code, stack.PatchHash):
	default:
		change, code, commits = false, false, true
	}
	messageHash := messageHashExpr(store)
	return scanValidationRun(store.db.QueryRowContext(ctx, `
		SELECT commit_hash, state, error, `+evidenceExpr(store)+`, change_id, patch_hash, `+messageHash+`, stack_key
		FROM branch_validation
		WHERE input = ?1 AND tier = ?10 AND (
			(commit_hash = ?2 AND (state IN ('retry', 'running', 'error') OR stack_key = ''))
			OR (state IN ('passed', 'failed', 'skipped') AND stack_key <> ''
				AND (NOT ?3 OR change_id = ?4)
				AND (NOT ?5 OR (patch_hash = ?6 AND (?7 = '' OR `+messageHash+` = ?7)))
				AND (NOT ?8 OR stack_key = ?9))
		)
		ORDER BY (state IN ('retry', 'running', 'error')) DESC, completed_at DESC, rowid DESC
		LIMIT 1
	`, key, stack.Tip, change, stack.ChangeID, code, stack.PatchHash, stack.MessageHash, commits, stack.Key, int(tier)))
}

func readLegacyValidationRun(ctx context.Context, store validationStore, stack commitstack.Stack, key string, tier config.Tier, triggers []config.Trigger) (validationRun, error) {
	if tier != 1 {
		return validationRun{}, nil
	}
	if !store.hasIdentities {
		return scanValidationRun(store.db.QueryRowContext(ctx, `
			SELECT commit_hash, state, error, `+evidenceExpr(store)+`, '', '', '', ''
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
	messageHash := messageHashExpr(store)
	return scanValidationRun(store.db.QueryRowContext(ctx, `
		SELECT commit_hash, state, error, `+evidenceExpr(store)+`, change_id, patch_hash, `+messageHash+`, stack_key
		FROM branch_validation
		WHERE input = ?1 AND (
			(commit_hash = ?2 AND (state IN ('retry', 'running', 'error') OR stack_key = ''))
			OR (state IN ('passed', 'failed', 'skipped') AND stack_key <> ''
				AND (NOT ?3 OR change_id = ?4)
				AND (NOT ?5 OR (patch_hash = ?6 AND (?7 = '' OR `+messageHash+` = ?7)))
				AND (NOT ?8 OR stack_key = ?9))
		)
		ORDER BY (state IN ('retry', 'running', 'error')) DESC, completed_at DESC, rowid DESC
		LIMIT 1
	`, key, stack.Tip, change, stack.ChangeID, code, stack.PatchHash, stack.MessageHash, commits, stack.Key))
}

func comparisonRun(ctx context.Context, store validationStore, stack commitstack.Stack, key string, tier config.Tier, displayed validationRun) (validationRun, error) {
	if displayed.state != nil {
		if displayed.state.Cached() {
			return displayed, nil
		}
	}
	if !store.hasIdentities {
		return validationRun{}, nil
	}
	if !store.hasTier {
		return legacyComparisonRun(ctx, store, stack, key, tier)
	}
	return scanValidationRun(store.db.QueryRowContext(ctx, `
		SELECT commit_hash, state, error, '', change_id, patch_hash, `+messageHashExpr(store)+`, stack_key
		FROM branch_validation
		WHERE input = ?1 AND tier = ?5 AND completed_at > 0 AND (
			(stack_key <> '' AND stack_key = ?2)
			OR (change_id <> '' AND change_id = ?3)
			OR (patch_hash <> '' AND patch_hash = ?4)
		)
		ORDER BY completed_at DESC, rowid DESC
		LIMIT 1
	`, key, stack.Key, stack.ChangeID, stack.PatchHash, int(tier)))
}

func legacyComparisonRun(ctx context.Context, store validationStore, stack commitstack.Stack, key string, tier config.Tier) (validationRun, error) {
	if tier != 1 {
		return validationRun{}, nil
	}
	return scanValidationRun(store.db.QueryRowContext(ctx, `
		SELECT commit_hash, state, error, '', change_id, patch_hash, `+messageHashExpr(store)+`, stack_key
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

func messageHashExpr(store validationStore) string {
	if store.hasMessageHash {
		return "message_hash"
	}
	return "''"
}

func scanValidationRun(row *sql.Row) (validationRun, error) {
	var run validationRun
	var rawState string
	err := row.Scan(&run.tip, &rawState, &run.failure, &run.evidence, &run.changeID, &run.patchHash, &run.messageHash, &run.stackKey)
	if errors.Is(err, sql.ErrNoRows) {
		return run, nil
	}
	if err != nil {
		return run, err
	}
	if rawState != "" {
		parsed, err := ParseState(rawState)
		if err != nil {
			return run, err
		}
		run.state = parsed
	}
	return run, nil
}

func openExistingState(ctx context.Context, gitDir string) (stateDB, bool, error) {
	db, ok, err := statedb.OpenExisting(ctx, gitDir, "branch_validation")
	if err != nil {
		return stateDB{}, false, err
	}
	if !ok {
		return stateDB{}, false, nil
	}
	return stateDB{DB: db}, true, nil
}

func requestValidationRetry(ctx context.Context, db *sql.DB, stack commitstack.Stack, key string, tier config.Tier) (bool, error) {
	res, err := db.ExecContext(ctx, `
		INSERT INTO branch_validation (commit_hash, input, tier, state, error, change_id, patch_hash, message_hash, stack_key)
		VALUES (?, ?, ?, 'retry', '', ?, ?, ?, ?)
		ON CONFLICT (commit_hash, input, tier) DO UPDATE SET
			state = excluded.state, error = '', evidence = ''
		WHERE branch_validation.state IN ('passed', 'failed', 'skipped', 'error')
	`, stack.Tip, key, int(tier), stack.ChangeID, stack.PatchHash, stack.MessageHash, stack.Key)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}
