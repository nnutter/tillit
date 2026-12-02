package repository_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/nnutter/tillit/internal/repository"
)

func TestStripGitEnvRemovesRepositoryOverrides(t *testing.T) {
	input := []string{
		"PATH=/usr/bin",
		"GIT_DIR=/tmp/repo/.git",
		"GIT_WORK_TREE=/tmp/repo",
		"GIT_INDEX_FILE=/tmp/index",
		"GIT_COMMON_DIR=/tmp/common",
		"GIT_OBJECT_DIRECTORY=/tmp/objects",
		"GIT_ALTERNATE_OBJECT_DIRECTORIES=/tmp/alt",
		"GIT_PREFIX=sub/",
		"GIT_EXEC_PATH=/usr/lib/git-core",
		"GIT_SEQUENCE_EDITOR=:",
		"GIT_AUTHOR_NAME=Keep Me",
		"HOME=/home/user",
	}
	got := repository.StripGitEnv(input)
	assert.Equal(t, []string{
		"PATH=/usr/bin",
		"GIT_AUTHOR_NAME=Keep Me",
		"HOME=/home/user",
	}, got)
}
