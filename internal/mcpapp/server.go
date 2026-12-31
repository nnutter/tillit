package mcpapp

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nnutter/commitstack"

	"github.com/nnutter/tillit/internal/config"
	"github.com/nnutter/tillit/internal/daemon"
	"github.com/nnutter/tillit/internal/feedback"
	"github.com/nnutter/tillit/internal/status"
	"github.com/nnutter/tillit/internal/validator"
	"github.com/nnutter/tillit/internal/verifier"
)

const (
	surfaceCard  = "card"
	surfacePanel = "panel"
	shortHashLen = 7
)

// Options configures the Tillit status MCP App server.
type Options struct {
	Version     string
	DefaultRepo string
	AppHTMLPath string
}

type repoInput struct {
	Repo string `json:"repo,omitempty" jsonschema:"Optional absolute path to a Git worktree. Omit to use the workspace root."`
}

type commitInput struct {
	Repo   string `json:"repo,omitempty" jsonschema:"Optional absolute path to a Git worktree. Omit to use the workspace root."`
	Commit string `json:"commit" jsonschema:"Full commit hash of the commit stack tip."`
}

type serverState struct {
	opts Options
}

func (s *serverState) actionResponse(ctx context.Context, repo string, roots []string, action, summary, warning string, actionErr error) (*mcp.CallToolResult, any, error) {
	payload := ActionResultPayload{
		StatusPayload: collectPayloadAt(ctx, repo, roots, ""),
		Action:        action,
		Summary:       summary,
		Warning:       warning,
	}
	if actionErr != nil {
		payload.Error = actionErr.Error()
		return textResult(actionErr.Error()), payload, nil
	}
	return textResult(cmp.Or(warning, summary)), payload, nil
}

func (s *serverState) collectPayload(ctx context.Context, session *mcp.ServerSession, explicitRepo, surface string) StatusPayload {
	repo, roots := resolveRepo(ctx, session, explicitRepo, s.opts.DefaultRepo)
	return collectPayloadAt(ctx, repo, roots, surface)
}

func (s *serverState) handleGetCommitDetail(ctx context.Context, req *mcp.CallToolRequest, in commitInput) (*mcp.CallToolResult, any, error) {
	repo, _ := resolveRepo(ctx, req.Session, in.Repo, s.opts.DefaultRepo)
	detail := buildCommitDetail(ctx, repo, in.Commit)
	return textResult(detail.Subject), detail, nil
}

func (s *serverState) handleGetStatus(ctx context.Context, req *mcp.CallToolRequest, in repoInput) (*mcp.CallToolResult, any, error) {
	payload := s.collectPayload(ctx, req.Session, in.Repo, "")
	return textResult(statusTextSummary(payload)), payload, nil
}

func (s *serverState) handleMergePR(ctx context.Context, req *mcp.CallToolRequest, in repoInput) (*mcp.CallToolResult, any, error) {
	repo, roots := resolveRepo(ctx, req.Session, in.Repo, s.opts.DefaultRepo)
	res, err := status.MergePullRequest(ctx, repo)
	var summary string
	if err == nil {
		summary = fmt.Sprintf("Merged pull request #%d.", res.Number)
	}
	return s.actionResponse(ctx, repo, roots, "merge_pr", summary, res.Warning, err)
}

func (s *serverState) handleOpenPanel(ctx context.Context, req *mcp.CallToolRequest, in repoInput) (*mcp.CallToolResult, any, error) {
	payload := s.collectPayload(ctx, req.Session, in.Repo, surfacePanel)
	return textResult(statusTextSummary(payload)), payload, nil
}

func (s *serverState) handleRetryCommit(ctx context.Context, req *mcp.CallToolRequest, in commitInput) (*mcp.CallToolResult, any, error) {
	repo, roots := resolveRepo(ctx, req.Session, in.Repo, s.opts.DefaultRepo)
	res, err := status.RetryStack(ctx, repo, in.Commit)
	summary, warn := formatRetryResult(in.Commit, res, err)
	return s.actionResponse(ctx, repo, roots, "retry_commit", summary, warn, err)
}

func (s *serverState) handleRetryFailed(ctx context.Context, req *mcp.CallToolRequest, in repoInput) (*mcp.CallToolResult, any, error) {
	repo, roots := resolveRepo(ctx, req.Session, in.Repo, s.opts.DefaultRepo)
	count, err := status.RetryFailed(ctx, repo)
	var summary string
	if err == nil {
		summary = fmt.Sprintf("Scheduled retry for %d failed commit stack(s).", count)
	}
	return s.actionResponse(ctx, repo, roots, "retry_failed", summary, "", err)
}

func (s *serverState) handleShowStatus(ctx context.Context, req *mcp.CallToolRequest, in repoInput) (*mcp.CallToolResult, any, error) {
	payload := s.collectPayload(ctx, req.Session, in.Repo, surfaceCard)
	return textResult(statusTextSummary(payload)), payload, nil
}

func (s *serverState) handleSkipCommit(ctx context.Context, req *mcp.CallToolRequest, in commitInput) (*mcp.CallToolResult, any, error) {
	repo, roots := resolveRepo(ctx, req.Session, in.Repo, s.opts.DefaultRepo)
	err := status.SkipStack(ctx, repo, in.Commit)
	var summary string
	if err == nil {
		summary = fmt.Sprintf("Skipped commit stack %s.", trimHash(in.Commit))
	}
	return s.actionResponse(ctx, repo, roots, "skip_commit", summary, "", err)
}

func (s *serverState) handleSquashFixups(ctx context.Context, req *mcp.CallToolRequest, in repoInput) (*mcp.CallToolResult, any, error) {
	repo, roots := resolveRepo(ctx, req.Session, in.Repo, s.opts.DefaultRepo)
	_, err := status.SquashFixups(ctx, repo)
	var summary string
	if err == nil {
		summary = "Squashed fixup commits."
	}
	return s.actionResponse(ctx, repo, roots, "squash_fixups", summary, "", err)
}

func (s *serverState) handleStartDaemon(ctx context.Context, req *mcp.CallToolRequest, in repoInput) (*mcp.CallToolResult, any, error) {
	repo, roots := resolveRepo(ctx, req.Session, in.Repo, s.opts.DefaultRepo)
	res, err := status.StartDaemon(ctx, repo, daemon.Options{})
	var summary string
	if err == nil {
		summary = formatDaemonStartSummary(res)
	}
	return s.actionResponse(ctx, repo, roots, "start_daemon", summary, "", err)
}

func (s *serverState) handleStopDaemon(ctx context.Context, req *mcp.CallToolRequest, in repoInput) (*mcp.CallToolResult, any, error) {
	repo, roots := resolveRepo(ctx, req.Session, in.Repo, s.opts.DefaultRepo)
	stopped, err := status.StopDaemon(ctx, repo)
	var summary string
	if err == nil {
		if stopped {
			summary = "Stopped Tillit daemon."
		} else {
			summary = "Tillit daemon is already stopped."
		}
	}
	return s.actionResponse(ctx, repo, roots, "stop_daemon", summary, "", err)
}

func (s *serverState) readAppResource(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
	htmlPath := cmp.Or(s.opts.AppHTMLPath, os.Getenv("TILLIT_MCP_APP_HTML"))
	html := embeddedHTML
	if htmlPath != "" {
		// #nosec G703 -- path is a user-configured HTML override for live UI iteration.
		data, err := os.ReadFile(htmlPath)
		if err != nil {
			return nil, fmt.Errorf("read app HTML override %s: %w", htmlPath, err)
		}
		html = string(data)
	}
	return &mcp.ReadResourceResult{
		Contents: []*mcp.ResourceContents{
			{
				URI:      req.Params.URI,
				MIMEType: ResourceMIMEType,
				Text:     html,
				Meta: mcp.Meta{
					"ui":                        map[string]any{"prefersBorder": false},
					"com.google.antigravity/ui": map[string]any{"scrollable": false},
				},
			},
		},
	}, nil
}

func (s *serverState) registerAppTools(server *mcp.Server) {
	appOnly := mcp.Meta{"ui": map[string]any{"visibility": []string{"app"}}}

	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_status",
		Title:       "Get Tillit status",
		Description: "Refresh Tillit status for a Git worktree.",
		Meta:        appOnly,
	}, s.handleGetStatus)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_commit_detail",
		Title:       "Get commit detail",
		Description: "Read validation evidence or live output for a commit stack.",
		Meta:        appOnly,
	}, s.handleGetCommitDetail)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "retry_commit",
		Title:       "Retry commit stack",
		Description: "Schedule validation and verification retry for a commit stack.",
		Meta:        appOnly,
	}, s.handleRetryCommit)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "retry_failed",
		Title:       "Retry failed commit stacks",
		Description: "Schedule retry for every failed commit stack on the branch.",
		Meta:        appOnly,
	}, s.handleRetryFailed)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "skip_commit",
		Title:       "Skip commit stack",
		Description: "Mark validation and verification skipped for a commit stack.",
		Meta:        appOnly,
	}, s.handleSkipCommit)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "merge_pr",
		Title:       "Merge pull request",
		Description: "Merge the branch pull request when GitHub reports it ready.",
		Meta:        appOnly,
	}, s.handleMergePR)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "squash_fixups",
		Title:       "Squash fixups",
		Description: "Run interactive autosquash rebase when all commit stacks passed or were skipped.",
		Meta:        appOnly,
	}, s.handleSquashFixups)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "start_daemon",
		Title:       "Start Tillit daemon",
		Description: "Start the detached Tillit daemon for a Git worktree.",
		Meta:        appOnly,
	}, s.handleStartDaemon)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "stop_daemon",
		Title:       "Stop Tillit daemon",
		Description: "Stop the running detached Tillit daemon for a Git worktree.",
		Meta:        appOnly,
	}, s.handleStopDaemon)
}

func (s *serverState) registerModelTools(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        "show_status",
		Title:       "Show Tillit status",
		Description: "Render an inline Tillit status card in the conversation for a Git worktree without starting the daemon.",
		Meta: mcp.Meta{
			"ui": map[string]any{"resourceUri": ResourceURI},
		},
	}, s.handleShowStatus)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "open_status_panel",
		Title:       "Tillit Status",
		Description: "Open or update the live Tillit Status side panel for a Git worktree without starting the daemon.",
		Meta: mcp.Meta{
			"ui": map[string]any{"resourceUri": ResourceURI},
			"com.google.antigravity/ui": map[string]any{
				"entrypoints": []map[string]any{
					{"type": "aux_pane", "title": "Tillit Status"},
				},
			},
		},
	}, s.handleOpenPanel)
}

// NewServer constructs an MCP server exposing the Tillit status UI resource,
// inline card and side panel tools, and app-only detail and action tools.
func NewServer(opts Options) *mcp.Server {
	state := &serverState{opts: opts}
	server := mcp.NewServer(
		&mcp.Implementation{
			Name:    "tillit-status",
			Version: cmp.Or(opts.Version, "dev"),
		},
		&mcp.ServerOptions{
			Capabilities: &mcp.ServerCapabilities{
				Resources: &mcp.ResourceCapabilities{},
				Tools:     &mcp.ToolCapabilities{},
			},
		},
	)

	server.AddResource(&mcp.Resource{
		URI:         ResourceURI,
		Name:        "Tillit Status",
		Description: "Interactive Tillit commit stack validation and verification status view.",
		MIMEType:    ResourceMIMEType,
		Meta: mcp.Meta{
			"ui":                        map[string]any{"prefersBorder": false},
			"com.google.antigravity/ui": map[string]any{"scrollable": false},
		},
	}, state.readAppResource)

	state.registerModelTools(server)
	state.registerAppTools(server)
	return server
}

// RunStdio runs the Tillit status MCP App server over standard input/output.
func RunStdio(ctx context.Context, opts Options) error {
	server := NewServer(opts)
	return server.Run(ctx, &mcp.StdioTransport{})
}

func collectPayloadAt(ctx context.Context, repo string, roots []string, surface string) StatusPayload {
	payload := StatusPayload{
		Surface:        surface,
		Repo:           repo,
		AvailableRepos: discoverRepos(ctx, repo, roots),
		UpdatedAt:      time.Now().UTC().Format(time.RFC3339),
	}
	snap, err := status.Collect(ctx, repo)
	if err != nil {
		payload.Error = err.Error()
		return payload
	}
	rep := status.BuildReport(snap)
	triggers := status.VisibleTriggers(snap.TriggerList, snap.Triggers)
	tiers := status.VisibleTiers(snap.Branch)
	payload.Report = new(rep)
	payload.Triggers = triggerStrings(triggers)
	payload.Tiers = tierInts(tiers)
	payload.Rebasing = snap.Daemon.Rebasing
	payload.CanSquash = status.CanSquashFixups(snap.Branch, snap.Daemon)
	payload.HasFailed = status.HasFailedOutcome(snap.Branch.Outcomes)
	payload.FixupCount = totalFixups(snap.Branch.Snapshot.Stacks)
	return payload
}

func buildCommitDetail(ctx context.Context, repo, hash string) CommitDetailPayload {
	detail := CommitDetailPayload{
		Repo:         repo,
		Commit:       hash,
		ID:           trimHash(hash),
		Validation:   "pending",
		Verification: status.Verification{Status: "pending"},
	}
	evidence, err := validator.ReportEvidence(ctx, repo)
	if err != nil {
		detail.ActionError = err.Error()
		return detail
	}
	outcome, found := findOutcome(evidence.Outcomes, hash)
	if !found {
		detail.ActionError = fmt.Sprintf("commit %s not found on branch", trimHash(hash))
		return detail
	}
	ids := status.StackIDs(evidence.Snapshot.Stacks)
	detail.ID = status.IDForTip(ids, outcome.Hash)
	detail.Subject = outcome.Subject
	detail.Base = outcome.Base
	detail.Validation = outcome.State.String()
	detail.TestedTip = outcome.TestedTip
	detail.Error = outcome.Error
	detail.Tiers = outcome.Tiers
	detail.Evidence = outcome.Evidence
	detail.Note = baseFailureNote(outcome)
	attachLiveLog(repo, outcome, &detail)
	attachVerification(ctx, repo, outcome.Hash, &detail)
	return detail
}

func attachLiveLog(repo string, outcome validator.BranchOutcome, detail *CommitDetailPayload) {
	if _, running := outcome.State.(validator.StateRunning); !running {
		return
	}
	live, err := validator.ReadLiveLog(repo, outcome.Hash)
	if err != nil {
		detail.ActionError = err.Error()
		return
	}
	detail.LiveLog = new(LiveLogPayload{
		Output:    live.Output,
		Truncated: live.Truncated,
		Active:    live.Active,
	})
}

func attachVerification(ctx context.Context, repo, hash string, detail *CommitDetailPayload) {
	snap, err := status.Collect(ctx, repo)
	if err != nil {
		return
	}
	for _, out := range snap.Verification.Outcomes {
		if out.Hash != hash {
			continue
		}
		detail.Verification = verificationSummary(out)
		return
	}
}

func verificationSummary(out verifier.BranchOutcome) status.Verification {
	if out.Error != "" {
		return status.Verification{Status: "error", Error: out.Error}
	}
	if out.Result == nil {
		return status.Verification{Status: "pending"}
	}
	return status.Verification{
		Status: string(out.Result.Status),
		Reason: out.Result.Reason,
	}
}

func findOutcome(outcomes []validator.BranchOutcome, hash string) (validator.BranchOutcome, bool) {
	for _, outcome := range outcomes {
		if outcome.Hash == hash {
			return outcome, true
		}
	}
	return validator.BranchOutcome{}, false
}

func baseFailureNote(outcome validator.BranchOutcome) string {
	if !outcome.Base {
		return ""
	}
	if _, failed := outcome.State.(validator.StateFailed); !failed {
		return ""
	}
	return feedback.BaseFailureNote
}

func formatDaemonStartSummary(res status.DaemonStartResult) string {
	if !res.Started {
		return "Tillit daemon is already running."
	}
	if res.PID > 0 {
		return fmt.Sprintf("Started Tillit daemon (PID %d).", res.PID)
	}
	return "Started Tillit daemon."
}

func formatRetryResult(hash string, res status.RetryResult, err error) (string, string) {
	if err != nil {
		return "", ""
	}
	if res.ResetValidation {
		return fmt.Sprintf("Retry scheduled for %s.", trimHash(hash)), ""
	}
	if res.ResetVerification {
		return fmt.Sprintf("Verification retry scheduled for %s.", trimHash(hash)), ""
	}
	return fmt.Sprintf("Commit stack %s is already pending or running.", trimHash(hash)), ""
}

func statusTextSummary(p StatusPayload) string {
	if p.Error != "" {
		return fmt.Sprintf("Tillit status error (%s): %s", p.Repo, p.Error)
	}
	if p.Rebasing {
		return fmt.Sprintf("Tillit (%s): Git rebase in progress (auto-paused).", p.Repo)
	}
	if p.Report == nil {
		return fmt.Sprintf("Tillit status (%s): unavailable.", p.Repo)
	}
	va := p.Report.Summary.Validation
	return fmt.Sprintf("Tillit %s (%s): daemon %s, %d passed, %d failed, %d running, %d pending, %d skipped, %d error.",
		p.Report.Branch, p.Repo, p.Report.Daemon,
		va["passed"], va["failed"], va["running"], va["pending"], va["skipped"], va["error"])
}

func triggerStrings(triggers []config.Trigger) []string {
	out := make([]string, 0, len(triggers))
	for _, t := range triggers {
		out = append(out, string(t))
	}
	return out
}

func tierInts(tiers []config.Tier) []int {
	out := make([]int, 0, len(tiers))
	for _, t := range tiers {
		out = append(out, int(t))
	}
	return out
}

func totalFixups(stacks []commitstack.Stack) int {
	var total int
	for _, stack := range stacks {
		if n := len(stack.Commits) - 1; n > 0 {
			total += n
		}
	}
	return total
}

func textResult(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content: []mcp.Content{
			&mcp.TextContent{Text: text},
		},
	}
}

func trimHash(hash string) string {
	if len(hash) <= shortHashLen {
		return hash
	}
	return hash[:shortHashLen]
}
