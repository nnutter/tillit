package pullrequest

import (
	"context"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nnutter/tillit/internal/repository"
)

// maxAge bounds how long Tillit reuses an observed status before asking GitHub
// again. Checks and reviews change without any local Git change.
const maxAge = 10 * time.Second

// listFields are the pull request fields Tillit reads from the GitHub CLI.
const listFields = "number,url,state,isDraft,mergeable,mergeStateStatus," +
	"reviewDecision,baseRefName,statusCheckRollup"

// Query identifies the branch whose pull request to report.
type Query struct {
	// Repo is the worktree path.
	Repo string
	// Branch is the branch name.
	Branch string
	// Head is the local branch tip.
	Head string
}

type cacheEntry struct {
	remoteTip string
	fetchedAt time.Time
	status    Status
}

var (
	cacheMu sync.Mutex
	cache   = make(map[string]cacheEntry)
)

// Lookup reports the pull request that proposes q's branch.
// It does not fail: a missing GitHub CLI or a GitHub error lands in
// Status.Unavailable so that the status view stays quiet.
func Lookup(ctx context.Context, q Query) Status {
	if q.Branch == "" {
		return Status{}
	}
	remote, pushed, err := repository.RemoteBranchTip(q.Repo, q.Branch)
	if err != nil {
		return Status{Unavailable: err.Error()}
	}
	key := cacheKey(q.Repo)
	if !pushed {
		return unpublishedStatus(ctx, q.Repo, key, false)
	}
	if remote.Tip != q.Head {
		return unpublishedStatus(ctx, q.Repo, key, true)
	}
	if cached, hasCached := loadCache(key, remote.Tip); hasCached && isFresh(cached) {
		return cached.status
	}
	status := lookupGitHub(ctx, q.Repo, q.Branch)
	status.InSync = true
	storeCache(key, remote.Tip, status)
	return status
}

// unpublishedStatus reports the last observed pull request for a branch that is
// not pushed. A pull request describes what Git last saw on the remote, so an
// unpushed branch normally needs no GitHub call. It still refreshes once stale
// when checks are pending, or when an open pull request loses its
// remote-tracking branch or already has a recorded merge rebase, so a merged
// pull request does not freeze on a pre-merge snapshot.
func unpublishedStatus(ctx context.Context, repo, key string, pushed bool) Status {
	cached, ok := loadLatest(key)
	if !ok {
		return Status{}
	}
	if needsUnpublishedRefresh(repo, pushed, cached.status) && !isFresh(cached) {
		cached.status = refreshChecks(ctx, repo, cached.status)
		storeCache(key, cached.remoteTip, cached.status)
	}
	cached.status.InSync = false
	return cached.status
}

// needsUnpublishedRefresh reports whether an unpublished cached pull request
// can still change state or check status on GitHub and should be refreshed once
// stale.
func needsUnpublishedRefresh(repo string, pushed bool, observed Status) bool {
	if observed.Number <= 0 {
		return false
	}
	if observed.Checks == ChecksPending {
		return true
	}
	if observed.State != StateOpen {
		return false
	}
	if !pushed {
		return true
	}
	return MergeRebased(repo, observed.Number)
}

// refreshChecks asks GitHub again for a known pull request by number. It keeps
// the observed status when GitHub cannot answer, so that a failing refresh costs
// one call per maxAge rather than one call per poll.
func refreshChecks(ctx context.Context, repo string, observed Status) Status {
	number := observed.Number
	if number <= 0 {
		return observed
	}
	if _, err := exec.LookPath("gh"); err != nil {
		return observed
	}
	out, err := runGH(ctx, repo, "pr", "view", strconv.Itoa(number), "--json", listFields)
	if err != nil {
		return observed
	}
	var pr ghPullRequest
	if err := json.Unmarshal(out, &pr); err != nil {
		return observed
	}
	if pr.Number <= 0 {
		return observed
	}
	return pr.status()
}

// isFresh reports whether a cached observation is recent enough to reuse.
func isFresh(cached cacheEntry) bool {
	return time.Since(cached.fetchedAt) < maxAge
}

// lookupGitHub reads the newest pull request whose head is branch.
func lookupGitHub(ctx context.Context, repo, branch string) Status {
	if _, err := exec.LookPath("gh"); err != nil {
		return Status{Unavailable: "the GitHub CLI (gh) is not installed"}
	}
	out, err := runGH(ctx, repo, "pr", "list", "--head", branch, "--state", "all",
		"--limit", "1", "--json", listFields)
	if err != nil {
		return Status{Unavailable: err.Error()}
	}
	var found []ghPullRequest
	if err := json.Unmarshal(out, &found); err != nil {
		return Status{Unavailable: fmt.Sprintf("read GitHub pull request list: %v", err)}
	}
	if len(found) == 0 {
		return Status{}
	}
	return found[0].status()
}

func runGH(ctx context.Context, repo string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "gh", args...)
	cmd.Dir = repo
	cmd.Env = repository.CleanEnv()
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("gh %s: %s", strings.Join(args, " "), ghErrorText(err))
	}
	return out, nil
}

// ghErrorText prefers the message GitHub sent to standard error.
func ghErrorText(err error) string {
	exitErr, ok := errors.AsType[*exec.ExitError](err)
	if !ok {
		return err.Error()
	}
	detail := strings.TrimSpace(string(exitErr.Stderr))
	if detail == "" {
		return exitErr.Error()
	}
	return detail
}

func cacheKey(repo string) string {
	abs, err := filepath.Abs(repo)
	if err != nil {
		return repo
	}
	return abs
}

// loadLatest returns the most recent observation for a worktree, whichever
// remote tip it was made for.
func loadLatest(key string) (cacheEntry, bool) {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	entry, ok := cache[key]
	return entry, ok
}

// loadCache returns a cached status only while the remote tip is unchanged.
func loadCache(key, remoteTip string) (cacheEntry, bool) {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	entry, ok := cache[key]
	if !ok {
		return cacheEntry{}, false
	}
	if entry.remoteTip != remoteTip {
		return cacheEntry{}, false
	}
	return entry, true
}

func storeCache(key, remoteTip string, status Status) {
	cacheMu.Lock()
	cache[key] = cacheEntry{remoteTip: remoteTip, fetchedAt: time.Now(), status: status}
	cacheMu.Unlock()
}
