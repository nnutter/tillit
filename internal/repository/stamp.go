package repository

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

const (
	maxHashedFileBytes = 1 << 20
	maxSymrefDepth     = 5
)

// WorktreeStamp returns a lightweight fingerprint of the Git state that
// determines branch snapshots for gitDir without spawning git subprocesses.
// When targetRef is non-empty, ok is false if HEAD is not an attached branch
// or either ref cannot be verified safely.
func WorktreeStamp(gitDir, targetRef string) (string, bool) {
	stamp, _, ok := worktreeStamps(gitDir, targetRef)
	return stamp, ok
}

func worktreeStamps(gitDir, targetRef string) (string, string, bool) {
	commonDir, err := CommonDir(gitDir)
	if err != nil {
		return "", "", false
	}
	worktreeRoot, err := WorktreeRoot(gitDir)
	if err != nil {
		return "", "", false
	}
	if hasReplaceRefs(commonDir) {
		return "", "", false
	}
	cfgStamp, ok := gitConfigStamp(gitDir, commonDir, worktreeRoot)
	if !ok {
		return "", "", false
	}
	refStamp, ok := gitRefsStamp(gitDir, commonDir, targetRef)
	if !ok {
		return "", "", false
	}
	sum := sha256.New()
	writeStampField(sum, "git-dir", gitDir)
	writeStampField(sum, "common-dir", commonDir)
	writeStampField(sum, "worktree-root", worktreeRoot)
	writeStampField(sum, "config", cfgStamp)
	writeStampField(sum, "refs", refStamp)
	return hex.EncodeToString(sum.Sum(nil)), cfgStamp, true
}

func hasReplaceRefs(commonDir string) bool {
	entries, err := os.ReadDir(filepath.Join(commonDir, "refs", "replace"))
	if errors.Is(err, os.ErrNotExist) {
		return false
	}
	if err != nil {
		return true
	}
	return len(entries) > 0
}

func gitConfigStamp(gitDir, commonDir, worktreeRoot string) (string, bool) {
	sum := sha256.New()
	writeGitEnvStamp(sum)
	if !writeFileContentOrStat(sum, "repo-config", filepath.Join(commonDir, "config")) {
		return "", false
	}
	if !writeFileContentOrStat(sum, "worktree-config", filepath.Join(gitDir, "config.worktree")) {
		return "", false
	}
	writeGlobalGitConfigStamp(sum)
	writeFileStat(sum, "info-attributes", filepath.Join(commonDir, "info", "attributes"))
	writeFileStat(sum, "worktree-attributes", filepath.Join(worktreeRoot, ".gitattributes"))
	return hex.EncodeToString(sum.Sum(nil)), true
}

func writeGitEnvStamp(sum hash.Hash) {
	keys := []string{
		"GIT_DIR",
		"GIT_WORK_TREE",
		"GIT_COMMON_DIR",
		"GIT_OBJECT_DIRECTORY",
		"GIT_ALTERNATE_OBJECT_DIRECTORIES",
		"GIT_CONFIG_GLOBAL",
		"GIT_CONFIG_SYSTEM",
		"GIT_CONFIG_NOSYSTEM",
		"GIT_CONFIG_COUNT",
		"GIT_CONFIG_PARAMETERS",
		"GIT_DIFF_OPTS",
		"GIT_ATTR_SOURCE",
		"HOME",
		"XDG_CONFIG_HOME",
	}
	for _, key := range keys {
		val, ok := os.LookupEnv(key)
		if !ok {
			writeStampField(sum, "env:"+key, "<unset>")
			continue
		}
		writeStampField(sum, "env:"+key, "="+val)
	}
}

func writeGlobalGitConfigStamp(sum hash.Hash) {
	if global, ok := os.LookupEnv("GIT_CONFIG_GLOBAL"); ok {
		writeFileStat(sum, "global-config", global)
		return
	}
	home, err := os.UserHomeDir()
	if err != nil {
		writeStampField(sum, "global-config", "<no-home>")
		return
	}
	writeFileStat(sum, "gitconfig", filepath.Join(home, ".gitconfig"))
	xdgConfig := os.Getenv("XDG_CONFIG_HOME")
	if xdgConfig == "" {
		xdgConfig = filepath.Join(home, ".config")
	}
	writeFileStat(sum, "xdg-gitconfig", filepath.Join(xdgConfig, "git", "config"))
}

func gitRefsStamp(gitDir, commonDir, targetRef string) (string, bool) {
	if reftableStamp, isReftable, ok := reftableRefsStamp(gitDir, commonDir); isReftable {
		return reftableStamp, ok
	}
	headBytes, err := os.ReadFile(filepath.Join(gitDir, "HEAD"))
	if err != nil {
		return "", false
	}
	head := strings.TrimSpace(string(headBytes))
	sum := sha256.New()
	writeStampField(sum, "head", head)
	if !writeHeadRefStamp(sum, gitDir, commonDir, head, targetRef != "") {
		return "", false
	}
	if !writeTargetRefStamp(sum, gitDir, commonDir, targetRef) {
		return "", false
	}
	return hex.EncodeToString(sum.Sum(nil)), true
}

func writeHeadRefStamp(sum hash.Hash, gitDir, commonDir, head string, strict bool) bool {
	refName, ok := strings.CutPrefix(head, "ref: ")
	if !ok {
		return !strict
	}
	refName = strings.TrimSpace(refName)
	if strict {
		if !strings.HasPrefix(refName, "refs/heads/") {
			return false
		}
	}
	refToken, resolved := refStateToken(gitDir, commonDir, refName, strict)
	if !resolved {
		return false
	}
	writeStampField(sum, "head-ref", refToken)
	return true
}

func writeTargetRefStamp(sum hash.Hash, gitDir, commonDir, targetRef string) bool {
	if targetRef == "" {
		writeFileStat(sum, "packed-refs", filepath.Join(commonDir, "packed-refs"))
		return true
	}
	targetToken, resolved := refStateToken(gitDir, commonDir, targetRef, true)
	if !resolved {
		return false
	}
	writeStampField(sum, "target-ref", targetToken)
	return true
}

func reftableRefsStamp(gitDir, commonDir string) (string, bool, bool) {
	commonTables := filepath.Join(commonDir, "reftable", "tables.list")
	if _, err := os.Stat(commonTables); errors.Is(err, os.ErrNotExist) {
		return "", false, false
	} else if err != nil {
		return "", true, false
	}
	sum := sha256.New()
	writeStampField(sum, "backend", "reftable")
	if !writeFileContentOrStat(sum, "head", filepath.Join(gitDir, "HEAD")) {
		return "", true, false
	}
	if !writeFileContentOrStat(sum, "common-tables", commonTables) {
		return "", true, false
	}
	if gitDir != commonDir {
		if !writeFileContentOrStat(sum, "worktree-tables", filepath.Join(gitDir, "reftable", "tables.list")) {
			return "", true, false
		}
	}
	return hex.EncodeToString(sum.Sum(nil)), true, true
}

func refStateToken(gitDir, commonDir, refName string, strict bool) (string, bool) {
	current := refName
	for range maxSymrefDepth {
		if !isSafeRefName(current) {
			return "", false
		}
		content, found, err := readLooseRef(gitDir, commonDir, current)
		if err != nil {
			return "", false
		}
		if !found {
			return packedRefToken(commonDir, current, strict)
		}
		if next, ok := strings.CutPrefix(content, "ref: "); ok {
			current = strings.TrimSpace(next)
			continue
		}
		if isHexObjectID(content) {
			return "loose:" + current + ":" + content, true
		}
		return "", false
	}
	return "", false
}

func packedRefToken(commonDir, refName string, strict bool) (string, bool) {
	packedPath := filepath.Join(commonDir, "packed-refs")
	info, err := os.Stat(packedPath)
	if errors.Is(err, os.ErrNotExist) {
		if strict {
			return "", false
		}
		return "missing:" + refName, true
	}
	if err != nil {
		return "", false
	}
	return "packed:" + refName + ":" + formatFileStat(info), true
}

func readLooseRef(gitDir, commonDir, refName string) (string, bool, error) {
	if gitDir != commonDir {
		content, found, err := readTrimmedRootFile(gitDir, refName)
		if err != nil {
			return "", false, err
		}
		if found {
			return content, true, nil
		}
	}
	return readTrimmedRootFile(commonDir, refName)
}

func readTrimmedRootFile(rootDir, relPath string) (string, bool, error) {
	root, err := os.OpenRoot(rootDir)
	if err != nil {
		return "", false, err
	}
	defer func() { _ = root.Close() }()
	data, err := root.ReadFile(filepath.FromSlash(relPath))
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return strings.TrimSpace(string(data)), true, nil
}

func isSafeRefName(name string) bool {
	if name == "" {
		return false
	}
	if strings.HasPrefix(name, "/") {
		return false
	}
	if strings.Contains(name, "..") {
		return false
	}
	return !strings.ContainsRune(name, '\x00')
}

func isHexObjectID(s string) bool {
	if len(s) != 40 {
		if len(s) != 64 {
			return false
		}
	}
	for i := range len(s) {
		if !isLowerHexDigit(s[i]) {
			return false
		}
	}
	return true
}

func isLowerHexDigit(b byte) bool {
	if b >= '0' {
		if b <= '9' {
			return true
		}
	}
	if b >= 'a' {
		return b <= 'f'
	}
	return false
}

func writeFileContentOrStat(sum hash.Hash, label, path string) bool {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		writeStampField(sum, label, "<missing>")
		return true
	}
	if err != nil {
		return false
	}
	if info.Size() > maxHashedFileBytes {
		writeStampField(sum, label, "stat:"+formatFileStat(info))
		return true
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	digest := sha256.Sum256(data)
	writeStampField(sum, label, "data:"+hex.EncodeToString(digest[:]))
	return true
}

func writeFileStat(sum hash.Hash, label, path string) {
	// #nosec G703 -- path is a Git repository/worktree/user config path resolved from Git's standard environment variables.
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		writeStampField(sum, label, "<missing>")
		return
	}
	if err != nil {
		writeStampField(sum, label, "err:"+err.Error())
		return
	}
	writeStampField(sum, label, formatFileStat(info))
}

func formatFileStat(info os.FileInfo) string {
	var dev, ino uint64
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		dev = uint64(st.Dev)
		ino = st.Ino
	}
	return fmt.Sprintf("%d:%d:%d:%d", dev, ino, info.Size(), info.ModTime().UnixNano())
}

func writeStampField(w io.Writer, label, value string) {
	_, _ = io.WriteString(w, label)
	_, _ = io.WriteString(w, "\x00")
	_, _ = io.WriteString(w, value)
	_, _ = io.WriteString(w, "\x00")
}
