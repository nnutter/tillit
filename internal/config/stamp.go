package config

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"github.com/nnutter/tillit/internal/repository"
)

const maxHashedConfigBytes = 1 << 20

// ExternalStamp returns a lightweight fingerprint of the external Tillit
// configuration layers (global, repository, and worktree Git directory).
func ExternalStamp(gitDir string) (string, bool) {
	sum := sha256.New()
	if !writeExternalStamp(sum, gitDir) {
		return "", false
	}
	return hex.EncodeToString(sum.Sum(nil)), true
}

// Stamp returns a lightweight fingerprint of all Tillit configuration layers,
// including the worktree root's .tillit/config.json file.
func Stamp(gitDir string) (string, bool) {
	sum := sha256.New()
	if !writeExternalStamp(sum, gitDir) {
		return "", false
	}
	root, err := repository.WorktreeRoot(gitDir)
	if err != nil {
		return "", false
	}
	if !writeConfigFileStamp(sum, "worktree-root", filepath.Join(root, ".tillit", "config.json")) {
		return "", false
	}
	return hex.EncodeToString(sum.Sum(nil)), true
}

func writeExternalStamp(sum hash.Hash, gitDir string) bool {
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	if !writeConfigFileStamp(sum, "global", filepath.Join(home, ".config", "tillit", "config.json")) {
		return false
	}
	common, err := repository.CommonDir(gitDir)
	if err != nil {
		return false
	}
	if !writeConfigFileStamp(sum, "repo", filepath.Join(common, "tillit", "config.json")) {
		return false
	}
	if common != gitDir {
		if !writeConfigFileStamp(sum, "worktree", filepath.Join(gitDir, "tillit", "config.json")) {
			return false
		}
	}
	return true
}

func writeConfigFileStamp(sum hash.Hash, label, path string) bool {
	// #nosec G703 -- path is one of Tillit's fixed configuration file locations.
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		writeStampEntry(sum, label, "<missing>")
		return true
	}
	if err != nil {
		return false
	}
	if info.Size() > maxHashedConfigBytes {
		writeStampEntry(sum, label, "stat:"+formatConfigStat(info))
		return true
	}
	// #nosec G703 -- path is one of Tillit's fixed configuration file locations.
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	digest := sha256.Sum256(data)
	writeStampEntry(sum, label, "data:"+hex.EncodeToString(digest[:]))
	return true
}

func formatConfigStat(info os.FileInfo) string {
	var dev, ino uint64
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		dev = uint64(st.Dev)
		ino = st.Ino
	}
	return fmt.Sprintf("%d:%d:%d:%d", dev, ino, info.Size(), info.ModTime().UnixNano())
}

func writeStampEntry(w io.Writer, label, value string) {
	_, _ = io.WriteString(w, label)
	_, _ = io.WriteString(w, "\x00")
	_, _ = io.WriteString(w, value)
	_, _ = io.WriteString(w, "\x00")
}
