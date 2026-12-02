package repository

import (
	"os"
	"strings"
)

// CleanEnv returns the current process environment with Git repository
// override variables removed so child commands target their own worktree.
func CleanEnv() []string {
	return StripGitEnv(os.Environ())
}

// StripGitEnv removes Git environment variables that redirect repository,
// worktree, index, or rebase state in subprocesses.
//
//constable:pure
func StripGitEnv(env []string) []string {
	kept := make([]string, 0, len(env))
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		if isGitEnvKey(key) {
			continue
		}
		kept = append(kept, entry)
	}
	return kept
}

//constable:pure
func isGitEnvKey(key string) bool {
	switch key {
	case "GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR":
		return true
	case "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES":
		return true
	case "GIT_PREFIX", "GIT_EXEC_PATH", "GIT_SEQUENCE_EDITOR":
		return true
	default:
		return false
	}
}
