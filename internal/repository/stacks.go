package repository

import (
	"context"
	"fmt"
	"strings"

	"github.com/nnutter/commitstack"
)

// SnapshotStacks selects the upstream base commit followed by the commit stacks
// on the current branch between its upstream and its tip. An original commit
// and its fixup!, reword!, and amend! commits form one stack. start must be in
// the user's worktree, not Tillit's checkout.
func SnapshotStacks(ctx context.Context, start string) (commitstack.Snapshot, error) {
	r := commitstack.New(start, nil)
	snapshot, err := r.Snapshot(ctx)
	if err != nil {
		return commitstack.Snapshot{}, err
	}
	if snapshot.Base == "" {
		return snapshot, nil
	}
	base, err := baseStack(ctx, r, snapshot)
	if err != nil {
		return commitstack.Snapshot{}, err
	}
	snapshot.Stacks = append([]commitstack.Stack{base}, snapshot.Stacks...)
	return snapshot, nil
}

func baseStack(ctx context.Context, r commitstack.Repository, snapshot commitstack.Snapshot) (commitstack.Stack, error) {
	out, err := r.GitOutput(ctx, "log", "-1", "--format=%P%x00%s%x00%(trailers:key=Change-Id,valueonly)", snapshot.Base)
	if err != nil {
		return commitstack.Stack{}, fmt.Errorf("read base commit %s: %w", snapshot.Base, err)
	}
	parts := strings.Split(out, "\x00")
	if len(parts) != 3 {
		return commitstack.Stack{}, fmt.Errorf("invalid base commit metadata for %s", snapshot.Base)
	}
	parents := strings.Fields(parts[0])
	stack := commitstack.Stack{
		Repo:     snapshot.Repo,
		Commits:  []string{snapshot.Base},
		Tip:      snapshot.Base,
		Subject:  strings.TrimSpace(parts[1]),
		Key:      snapshot.Base,
		ChangeID: strings.TrimSpace(parts[2]),
	}
	if len(parents) == 1 {
		parent := parents[0]
		patchHash, err := r.PatchHash(ctx, parent, snapshot.Base)
		if err != nil {
			return commitstack.Stack{}, fmt.Errorf("hash base commit %s: %w", snapshot.Base, err)
		}
		stack.Base = parent
		stack.PatchHash = patchHash
	}
	return stack, nil
}
