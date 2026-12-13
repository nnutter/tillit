package repository

import (
	"errors"

	"github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/plumbing"
)

// DefaultRemote is the remote Tillit assumes when a branch tracks no remote.
const DefaultRemote = "origin"

// RemoteBranch describes the remote-tracking branch that mirrors a local branch.
type RemoteBranch struct {
	// Remote is the remote the local branch tracks.
	Remote string
	// Tip is the commit Git last observed for the branch on the remote.
	Tip string
}

// RemoteBranchTip resolves the remote-tracking branch that mirrors branch.
// It reports false when no such ref exists, which means Git has not seen the
// branch on a remote.
func RemoteBranchTip(start, branch string) (RemoteBranch, bool, error) {
	repo, _, err := Open(start)
	if err != nil {
		return RemoteBranch{}, false, err
	}
	defer func() { _ = repo.Close() }()
	remote := trackedRemote(repo, branch)
	ref, err := repo.Reference(plumbing.NewRemoteReferenceName(remote, branch), true)
	if errors.Is(err, plumbing.ErrReferenceNotFound) {
		return RemoteBranch{Remote: remote}, false, nil
	}
	if err != nil {
		return RemoteBranch{}, false, err
	}
	return RemoteBranch{Remote: remote, Tip: ref.Hash().String()}, true, nil
}

// trackedRemote reports the remote a branch tracks, falling back to the
// default remote when the branch has no remote configuration.
func trackedRemote(repo *git.Repository, branch string) string {
	cfg, err := repo.Config()
	if err != nil {
		return DefaultRemote
	}
	tracked := cfg.Branches[branch]
	if tracked == nil {
		return DefaultRemote
	}
	if tracked.Remote == "" || isLocalRemote(tracked.Remote) {
		return DefaultRemote
	}
	return tracked.Remote
}

// isLocalRemote reports whether remote names the worktree itself instead of a
// configured remote.
func isLocalRemote(remote string) bool {
	return remote == "."
}
