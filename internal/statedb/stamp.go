package statedb

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
)

const sqliteHeaderSize = 100

// Stamp returns a lightweight fingerprint of the worktree state database
// without opening a SQLite connection. It combines file metadata with SQLite's
// header change counter so in-place commits are detected even within the same
// filesystem timestamp tick.
func Stamp(gitDir string) (string, bool) {
	path := Path(gitDir)
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return "missing", true
	}
	if err != nil {
		return "", false
	}
	header, ok := readSQLiteHeaderStamp(path)
	if !ok {
		return "", false
	}
	wal := statToken(path + "-wal")
	return fmt.Sprintf("%s|%s|%s", formatStat(info), header, wal), true
}

func readSQLiteHeaderStamp(path string) (string, bool) {
	file, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer func() { _ = file.Close() }()
	var buf [sqliteHeaderSize]byte
	n, err := io.ReadFull(file, buf[:])
	if errors.Is(err, io.EOF) {
		return "empty", true
	}
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return "short:" + hex.EncodeToString(buf[:n]), true
	}
	if err != nil {
		return "", false
	}
	changeCounter := binary.BigEndian.Uint32(buf[24:28])
	versionValidFor := binary.BigEndian.Uint32(buf[92:96])
	return fmt.Sprintf("v:%d:%d", changeCounter, versionValidFor), true
}

func statToken(path string) string {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return "missing"
	}
	if err != nil {
		return "err:" + err.Error()
	}
	return formatStat(info)
}

func formatStat(info os.FileInfo) string {
	var dev, ino uint64
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		dev = uint64(st.Dev)
		ino = st.Ino
	}
	return fmt.Sprintf("%d:%d:%d:%d", dev, ino, info.Size(), info.ModTime().UnixNano())
}
