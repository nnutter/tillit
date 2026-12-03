package statedb_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/tillit/internal/statedb"
)

func TestOpenEnforcesOwnerOnlyPermissions(t *testing.T) {
	gitDir := t.TempDir()
	db, err := statedb.Open(t.Context(), gitDir)
	require.NoError(t, err)
	require.NoError(t, db.Close())

	info, err := os.Stat(statedb.Path(gitDir))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	require.NoError(t, os.Chmod(statedb.Path(gitDir), 0o644))
	db, err = statedb.Open(t.Context(), gitDir)
	require.NoError(t, err)
	require.NoError(t, db.Close())

	info, err = os.Stat(statedb.Path(gitDir))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}

func TestOpenExistingAndReadOnlyCheckFileAndTable(t *testing.T) {
	gitDir := t.TempDir()

	db, ok, err := statedb.OpenReadOnly(t.Context(), gitDir, "items")
	require.NoError(t, err)
	assert.False(t, ok)
	assert.Nil(t, db)

	db, ok, err = statedb.OpenExisting(t.Context(), gitDir, "items")
	require.NoError(t, err)
	assert.False(t, ok)
	assert.Nil(t, db)

	db, err = statedb.Open(t.Context(), gitDir)
	require.NoError(t, err)
	require.NoError(t, db.Close())

	_, ok, err = statedb.OpenReadOnly(t.Context(), gitDir, "items")
	require.NoError(t, err)
	assert.False(t, ok)

	db, err = statedb.Open(t.Context(), gitDir)
	require.NoError(t, err)
	_, err = db.ExecContext(t.Context(), `CREATE TABLE items (id INTEGER PRIMARY KEY)`)
	require.NoError(t, err)
	require.NoError(t, db.Close())

	ro, ok, err := statedb.OpenReadOnly(t.Context(), gitDir, "items")
	require.NoError(t, err)
	require.True(t, ok)
	require.NoError(t, ro.Close())

	rw, ok, err := statedb.OpenExisting(t.Context(), gitDir, "items")
	require.NoError(t, err)
	require.True(t, ok)
	require.NoError(t, rw.Close())

	assert.Equal(t, filepath.Join(gitDir, "tillit", "state.db"), statedb.Path(gitDir))
}
