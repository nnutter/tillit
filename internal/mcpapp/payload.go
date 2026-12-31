package mcpapp

import (
	"github.com/nnutter/tillit/internal/status"
	"github.com/nnutter/tillit/internal/validator"
)

// RepoOption identifies a discovered Git worktree selectable in the UI.
type RepoOption struct {
	Path    string `json:"path"`
	Branch  string `json:"branch,omitempty"`
	Current bool   `json:"current,omitzero"`
}

// StatusPayload is the structured payload returned for status views.
type StatusPayload struct {
	Surface        string         `json:"surface,omitempty"`
	Repo           string         `json:"repo"`
	AvailableRepos []RepoOption   `json:"available_repos,omitempty"`
	Triggers       []string       `json:"triggers,omitempty"`
	Tiers          []int          `json:"tiers,omitempty"`
	CanSquash      bool           `json:"can_squash,omitzero"`
	HasFailed      bool           `json:"has_failed,omitzero"`
	FixupCount     int            `json:"fixup_count,omitzero"`
	Rebasing       bool           `json:"rebasing,omitzero"`
	Report         *status.Report `json:"report,omitzero"`
	Error          string         `json:"error,omitempty"`
	Message        string         `json:"message,omitempty"`
	UpdatedAt      string         `json:"updated_at,omitempty"`
}

// ActionResultPayload combines a refreshed status view with action outcome text.
type ActionResultPayload struct {
	StatusPayload
	Action  string `json:"action,omitempty"`
	Summary string `json:"summary,omitempty"`
	Warning string `json:"warning,omitempty"`
}

// LiveLogPayload holds streamed output for an actively running validation.
type LiveLogPayload struct {
	Output    string `json:"output"`
	Truncated bool   `json:"truncated,omitzero"`
	Active    bool   `json:"active,omitzero"`
}

// CommitDetailPayload holds recorded evidence or live logs for one commit stack.
type CommitDetailPayload struct {
	Repo         string                  `json:"repo"`
	Commit       string                  `json:"commit"`
	ID           string                  `json:"id"`
	Subject      string                  `json:"subject"`
	Base         bool                    `json:"base,omitzero"`
	Validation   string                  `json:"validation"`
	TestedTip    string                  `json:"tested_tip,omitempty"`
	Error        string                  `json:"error,omitempty"`
	Note         string                  `json:"note,omitempty"`
	Tiers        []validator.TierOutcome `json:"tiers,omitempty"`
	Evidence     *validator.Evidence     `json:"evidence,omitzero"`
	LiveLog      *LiveLogPayload         `json:"live_log,omitzero"`
	Verification status.Verification     `json:"verification"`
	ActionError  string                  `json:"action_error,omitempty"`
}
