package daemon

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/nnutter/tillit/internal/config"
	"github.com/nnutter/tillit/internal/gortex"
)

const (
	gortexRetryBase      = 2 * time.Second
	gortexRetryMax       = 30 * time.Second
	gortexUntrackTimeout = 1500 * time.Millisecond
)

type gortexSync struct {
	mu         sync.Mutex
	lastStamp  string
	retryStamp string
	retryAfter time.Time
	backoff    time.Duration
	running    bool
}

func (g *gortexSync) finish(stamp string, hasStamp bool, err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.running = false
	if err == nil {
		if hasStamp {
			g.lastStamp = stamp
		}
		g.retryStamp = ""
		g.backoff = 0
		g.retryAfter = time.Time{}
		return
	}
	if g.backoff <= 0 {
		g.backoff = gortexRetryBase
	} else {
		g.backoff = min(g.backoff*2, gortexRetryMax)
	}
	g.retryStamp = stamp
	g.retryAfter = time.Now().Add(g.backoff)
}

func (g *gortexSync) inBackoffLocked(stamp string) bool {
	if g.retryStamp != stamp {
		return false
	}
	return time.Now().Before(g.retryAfter)
}

func (g *gortexSync) start(stamp string, hasStamp bool) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.running {
		return false
	}
	if hasStamp {
		if g.lastStamp == stamp {
			return false
		}
		if g.inBackoffLocked(stamp) {
			return false
		}
	}
	g.running = true
	return true
}

func (g *gortexSync) trigger(ctx context.Context, wg *sync.WaitGroup, repoPath, gitDir string) {
	stamp, ok := config.Stamp(gitDir)
	if !g.start(stamp, ok) {
		return
	}
	wg.Go(func() {
		err := gortex.Ensure(ctx, repoPath)
		if err != nil {
			if ctx.Err() == nil {
				slog.WarnContext(ctx, "Gortex setup failed", "repo", repoPath, "err", err)
			}
		}
		g.finish(stamp, ok, err)
	})
}

func untrackGortex(repoPath string) {
	ctx, cancel := context.WithTimeout(context.Background(), gortexUntrackTimeout)
	defer cancel()
	if err := gortex.Untrack(ctx, repoPath); err != nil {
		slog.Warn("Gortex untrack failed", "repo", repoPath, "err", err)
	}
}
