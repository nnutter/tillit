package verifier

import (
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"os/exec"
	"path"
	"strings"
	"sync"

	"github.com/nnutter/commitstack"

	"github.com/nnutter/tillit/internal/repository"
)

const (
	singleFileChangeRequired = "commit must modify exactly one file"
	maxDiscoveryCache        = 1024
)

type discoveryKey struct {
	parent, hash string
}

type discoveryEntry struct {
	input  verificationInput
	reason string
}

var (
	discoveryMu    sync.Mutex
	discoveryCache = make(map[discoveryKey]discoveryEntry)
)

// VerifyCommit compares the immutable trees of a commit and its only parent.
// hash must be a full hexadecimal Git object ID. Unsupported commit shapes
// return a Bypassed result; Git and cancellation failures return an error.
func VerifyCommit(ctx context.Context, repo, hash string) (Result, error) {
	if !validHashLength(hash) {
		return Result{}, fmt.Errorf("commit hash must be a full object ID")
	}
	if _, err := hex.DecodeString(hash); err != nil {
		return Result{}, fmt.Errorf("invalid commit hash: %w", err)
	}
	commit, err := gitOutput(ctx, repo, "cat-file", "commit", hash)
	if err != nil {
		return Result{}, err
	}
	parents := commitParents(commit)
	if len(parents) != 1 {
		return bypassedCommit("commit must have exactly one parent"), nil
	}
	return verifyChange(ctx, repo, parents[0], hash)
}

// VerifyStack compares the immutable trees before a commit stack's original
// commit and at its tip, so attached fixups count as part of one change.
func VerifyStack(ctx context.Context, repo string, stack commitstack.Stack) (Result, error) {
	if !validHashLength(stack.Base) || !validHashLength(stack.Tip) {
		return Result{}, fmt.Errorf("stack must use full object IDs")
	}
	return verifyChange(ctx, repo, stack.Base, stack.Tip)
}

type verificationInput struct {
	path, beforeBlob, afterBlob string
}

func verifyChange(ctx context.Context, repo, parent, hash string) (Result, error) {
	input, reason, err := discoverVerificationInput(ctx, repo, parent, hash)
	if err != nil {
		return Result{}, err
	}
	if reason != "" {
		return bypassedCommit(reason), nil
	}
	return analyzeVerificationInput(ctx, repo, input)
}

func discoverVerificationInput(ctx context.Context, repo, parent, hash string) (verificationInput, string, error) {
	if entry, ok := lookupDiscovery(parent, hash); ok {
		return entry.input, entry.reason, nil
	}
	input, reason, err := discoverUncached(ctx, repo, parent, hash)
	if err != nil {
		return verificationInput{}, "", err
	}
	storeDiscovery(parent, hash, discoveryEntry{input: input, reason: reason})
	return input, reason, nil
}

func lookupDiscovery(parent, hash string) (discoveryEntry, bool) {
	discoveryMu.Lock()
	entry, ok := discoveryCache[discoveryKey{parent: parent, hash: hash}]
	discoveryMu.Unlock()
	return entry, ok
}

func storeDiscovery(parent, hash string, entry discoveryEntry) {
	discoveryMu.Lock()
	if len(discoveryCache) >= maxDiscoveryCache {
		clear(discoveryCache)
	}
	discoveryCache[discoveryKey{parent: parent, hash: hash}] = entry
	discoveryMu.Unlock()
}

func discoverUncached(ctx context.Context, repo, parent, hash string) (verificationInput, string, error) {
	out, err := gitOutput(ctx, repo, "diff-tree", "-r", "--no-renames", "-z", parent, hash)
	if err != nil {
		return verificationInput{}, "", err
	}
	input, reason, err := parseSingleDiffChange(out)
	if err != nil {
		return verificationInput{}, "", err
	}
	if reason != "" {
		return verificationInput{}, reason, nil
	}
	sibling, err := dirHasGoSibling(ctx, repo, hash, input.path)
	if err != nil {
		return verificationInput{}, "", err
	}
	if sibling {
		return verificationInput{}, "Go file has a sibling Go file", nil
	}
	return input, "", nil
}

func parseSingleDiffChange(out []byte) (verificationInput, string, error) {
	if len(out) == 0 {
		return verificationInput{}, singleFileChangeRequired, nil
	}
	meta, rest, ok := bytes.Cut(out, []byte{0})
	if !ok {
		return verificationInput{}, "", fmt.Errorf("invalid git diff-tree entry")
	}
	changedPath, trailing, ok := bytes.Cut(rest, []byte{0})
	if !ok {
		return verificationInput{}, "", fmt.Errorf("invalid git diff-tree path")
	}
	if len(trailing) != 0 {
		return verificationInput{}, singleFileChangeRequired, nil
	}
	header, ok := strings.CutPrefix(string(meta), ":")
	if !ok {
		return verificationInput{}, "", fmt.Errorf("invalid git diff-tree header")
	}
	fields := strings.Fields(header)
	if len(fields) != 5 {
		return verificationInput{}, "", fmt.Errorf("invalid git diff-tree header")
	}
	name := string(changedPath)
	if !regularGoDiff(fields[0], fields[1], fields[4], name) {
		return verificationInput{}, "change must modify one regular Go file without changing its mode", nil
	}
	return verificationInput{path: name, beforeBlob: fields[2], afterBlob: fields[3]}, "", nil
}

func regularGoDiff(oldMode, newMode, status, name string) bool {
	if status != "M" {
		return false
	}
	if oldMode != newMode {
		return false
	}
	if oldMode != "100644" {
		if oldMode != "100755" {
			return false
		}
	}
	return strings.HasSuffix(name, ".go")
}

func dirHasGoSibling(ctx context.Context, repo, revision, changed string) (bool, error) {
	dir := path.Dir(changed)
	treeSpec := revision
	if dir != "." {
		treeSpec = revision + ":" + dir
	}
	out, err := gitOutput(ctx, repo, "ls-tree", "-z", treeSpec)
	if err != nil {
		return false, err
	}
	base := path.Base(changed)
	for record := range strings.SplitSeq(string(out), "\x00") {
		if record == "" {
			continue
		}
		meta, name, ok := strings.Cut(record, "\t")
		fields := strings.Fields(meta)
		if !ok {
			return false, fmt.Errorf("invalid git tree entry")
		}
		if len(fields) != 3 {
			return false, fmt.Errorf("invalid git tree entry")
		}
		if isSiblingGoEntry(fields[1], name, base) {
			return true, nil
		}
	}
	return false, nil
}

func isSiblingGoEntry(kind, name, changedBase string) bool {
	if kind == "tree" {
		return false
	}
	if name == changedBase {
		return false
	}
	return strings.HasSuffix(name, ".go")
}

func analyzeVerificationInput(ctx context.Context, repo string, input verificationInput) (Result, error) {
	oldBlob, err := gitOutput(ctx, repo, "cat-file", "blob", input.beforeBlob)
	if err != nil {
		return Result{}, err
	}
	newBlob, err := gitOutput(ctx, repo, "cat-file", "blob", input.afterBlob)
	if err != nil {
		return Result{}, err
	}
	return Verify(input.path, oldBlob, newBlob), nil
}

func validHashLength(hash string) bool {
	switch len(hash) {
	case 40, 64:
		return true
	default:
		return false
	}
}

func commitParents(commit []byte) []string {
	var parents []string
	for line := range strings.SplitSeq(string(commit), "\n") {
		if line == "" {
			break
		}
		if parent, ok := strings.CutPrefix(line, "parent "); ok {
			parents = append(parents, parent)
		}
	}
	return parents
}

func bypassedCommit(reason string) Result { return Result{Status: Bypassed, Reason: reason} }

func gitOutput(ctx context.Context, repo string, args ...string) ([]byte, error) {
	args = append([]string{"--no-replace-objects", "-C", repo}, args...)
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Env = repository.CleanEnv()
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git command failed: %w", err)
	}
	return out, nil
}
