package pullrequest

import (
	"context"
	"errors"
	"fmt"
)

// ErrNoPullRequest reports that a merge was requested without a pull request.
var ErrNoPullRequest = errors.New("no pull request")

// Merge merges the pull request numbered number with a merge commit, which
// keeps the commits Tillit validated instead of collapsing them into one.
func Merge(ctx context.Context, repo string, number int) error {
	if number <= 0 {
		return ErrNoPullRequest
	}
	if _, err := runGH(ctx, repo, "pr", "merge", fmt.Sprintf("%d", number), "--merge"); err != nil {
		return err
	}
	forget(repo)
	return nil
}

func forget(repo string) {
	cacheMu.Lock()
	delete(cache, cacheKey(repo))
	cacheMu.Unlock()
}
