package status

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/nnutter/commitstack"
	"github.com/nnutter/gittest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/tillit/internal/config"
	"github.com/nnutter/tillit/internal/daemon"
	"github.com/nnutter/tillit/internal/ui"
	"github.com/nnutter/tillit/internal/validator"
	"github.com/nnutter/tillit/internal/verifier"
)

var ansiPattern = regexp.MustCompile(`\x1b\[[0-9;]*[a-zA-Z]`)

// squashTimeout bounds waits for Git-heavy squash operations on loaded machines.
const squashTimeout = 60 * time.Second

func stripANSI(s string) string {
	return ansiPattern.ReplaceAllString(s, "")
}

func sampleStatusData() (validator.BranchResult, verifier.BranchResult) {
	branch := validator.BranchResult{
		Snapshot: commitstack.Snapshot{
			Branch: "feature",
			Head:   "aaaaaaa1111111",
			Base:   "00000000000000",
		},
		Outcomes: []validator.BranchOutcome{
			{
				Hash:       "aaaaaaa1111111",
				Subject:    "First commit",
				State:      validator.StatePassed{},
				Identities: validator.IdentityStatus{Change: "ok", Code: "stale", Commits: "stale"},
			},
			{
				Hash:       "bbbbbbb2222222",
				Subject:    "Second commit",
				State:      validator.StateError{},
				Error:      "validate command is not configured",
				Identities: validator.IdentityStatus{Change: "—", Code: "new", Commits: "new", Warning: "Change-Id is missing"},
			},
		},
	}
	verification := verifier.BranchResult{
		Snapshot: branch.Snapshot,
		Outcomes: []verifier.BranchOutcome{
			{
				Hash:   "aaaaaaa1111111",
				Result: &verifier.Result{Status: verifier.Verified},
			},
			{
				Hash: "bbbbbbb2222222",
				Result: &verifier.Result{
					Status: verifier.Bypassed,
					Reason: "commit must modify exactly one file",
				},
			},
		},
	}
	return branch, verification
}

func TestViewStacksValidationAndVerificationSummaries(t *testing.T) {
	branch, verification := sampleStatusData()
	m := NewModelWithRepo(branch, verification, daemon.State{Running: true}, ui.New(true, true), "/tmp/repo", 250*time.Millisecond)

	var validLine, verifLine string
	for line := range strings.SplitSeq(m.View().Content, "\n") {
		if strings.Contains(line, "Validation:") {
			validLine = line
		}
		if strings.Contains(line, "Verification:") {
			verifLine = line
		}
	}

	require.NotEmpty(t, validLine)
	require.NotEmpty(t, verifLine)
	assert.NotEqual(t, validLine, verifLine, "validation and verification summaries should be on separate lines")
	assert.LessOrEqual(t, lipgloss.Width(strings.TrimSpace(validLine)), 80)
	assert.LessOrEqual(t, lipgloss.Width(strings.TrimSpace(verifLine)), 80)
}

func TestTableShowsOnlyStatusBadgesWithoutDescriptions(t *testing.T) {
	branch, verification := sampleStatusData()
	m := NewModelWithRepo(branch, verification, daemon.State{Running: true}, ui.New(true, true), "/tmp/repo", 250*time.Millisecond)

	view := m.View().Content
	assert.Contains(t, view, "✓")
	assert.Contains(t, view, "▲")
	assert.Contains(t, view, "↷")
	assert.NotContains(t, view, "○ bypassed")
	assert.NotContains(t, view, "validate command is not configured")
	assert.NotContains(t, view, "commit must modify exactly one file")
}

func TestTableShowsEnabledTriggersAndValidationTiers(t *testing.T) {
	branch, verification := sampleStatusData()
	branch.Outcomes[0].Tiers = []validator.TierOutcome{
		{Tier: 1, State: validator.StatePassed{}},
		{Tier: 3, State: validator.StateFailed{}},
	}
	branch.Outcomes[1].Tiers = []validator.TierOutcome{
		{Tier: 1, State: validator.StateFailed{}},
		{Tier: 3, State: validator.StatePassed{}},
	}

	m := NewModelWithRepo(branch, verification, daemon.State{}, ui.New(true, true), "/tmp/repo", defaultRefreshInterval)
	m.triggerList = []config.Trigger{config.TriggerCode, config.TriggerCommits}
	m.triggers = "code, commits"
	view, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	full := stripANSI(view.View().Content)
	var header string
	for line := range strings.SplitSeq(full, "\n") {
		if strings.Contains(line, "Subject") {
			header = line
			break
		}
	}
	require.NotEmpty(t, header)
	assert.Regexp(t, `ID +T1 +T3 +Ve +Code +Cmt +Subject`, header)
	assert.NotContains(t, header, "Chg")
	assert.NotContains(t, header, "Change")
	assert.Regexp(t, `aaaaaaa\s+✓\s+✗\s+✓`, full)
	assert.Regexp(t, `bbbbbbb\s+✗\s+✓\s+↷`, full)

	view, _ = view.Update(tea.KeyPressMsg{Code: 'v', Text: "v"})
	view, _ = view.Update(tea.WindowSizeMsg{Width: 42, Height: 80})
	compact := stripANSI(view.View().Content)
	assert.Regexp(t, `ID +T1 +T3 +Ve +Code +Cmt +Subject`, compact)
	assert.NotContains(t, compact, "Chg")
	assert.LessOrEqual(t, lipgloss.Width(compact), 42)
	assert.NotContains(t, compact, "passed")
	assert.NotContains(t, compact, "bypassed")
}

func TestSelectedRowShowsIndicatorWithoutIndenting(t *testing.T) {
	branch, verification := sampleStatusData()
	m := NewModelWithRepo(branch, verification, daemon.State{Running: true}, ui.New(true, true), "/tmp/repo", 250*time.Millisecond)

	findLine := func(content, substr string) string {
		for line := range strings.SplitSeq(content, "\n") {
			plain := stripANSI(line)
			if strings.Contains(plain, substr) {
				return plain
			}
		}
		return ""
	}

	colOf := func(line, substr string) int {
		idx := strings.Index(line, substr)
		require.NotEqual(t, -1, idx, "substring %q not found in %q", substr, line)
		return lipgloss.Width(line[:idx])
	}

	view := m.View().Content
	header := findLine(view, "ID")
	row0 := findLine(view, "First commit")
	row1 := findLine(view, "Second commit")
	require.NotEmpty(t, header)
	require.NotEmpty(t, row0)
	require.NotEmpty(t, row1)

	assert.Contains(t, row0, "▸")
	assert.NotContains(t, row1, "▸")
	assert.Equal(t, colOf(header, "ID"), colOf(row0, "aaaaaaa"), "selected row should align with header")
	assert.Equal(t, colOf(row0, "aaaaaaa"), colOf(row1, "bbbbbbb"), "selected and unselected rows should align")

	next, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	moved := next.(model)
	view = moved.View().Content
	row0 = findLine(view, "First commit")
	row1 = findLine(view, "Second commit")
	assert.NotContains(t, row0, "▸")
	assert.Contains(t, row1, "▸")
	assert.Equal(t, colOf(row0, "aaaaaaa"), colOf(row1, "bbbbbbb"), "alignment should hold after moving selection")
}

func TestSwitchStatusViewPreservesSelectionAndRefreshes(t *testing.T) {
	branch, verification := sampleStatusData()
	branch.Outcomes[1].Hash = "aabbbbb2222222"
	branch.Outcomes[1].Subject = "Refactor: Second commit"
	verification.Outcomes[1].Hash = branch.Outcomes[1].Hash
	branch.Outcomes = append(branch.Outcomes, validator.BranchOutcome{
		Hash: "bbbbbbb3333333", Subject: "Upstream", Base: true, State: validator.StateSkipped{},
	}, validator.BranchOutcome{
		Hash: "ccccccc4444444", Subject: "Active change", State: validator.StateRunning{},
	})
	m := NewModelWithRepo(branch, verification, daemon.State{Running: true}, ui.New(true, true), "/tmp/repo", defaultRefreshInterval)
	m.triggers = "change, code, commits"
	view, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	initial := stripANSI(view.View().Content)
	assert.Regexp(t, `ID +Va +Ve +Chg +Code +Cmt +Subject`, initial)
	assert.Contains(t, initial, "Triggers: change, code, commits")
	assert.Contains(t, initial, "RF: Second commit")
	assert.Contains(t, initial, "View")
	assert.NotContains(t, initial, "v view")

	toggle := tea.KeyPressMsg{Code: 'v', Text: "v"}
	view, _ = view.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	view, _ = view.Update(toggle)
	assert.Equal(t, 100, lipgloss.Width(view.View().Content), "compact view uses the terminal width")
	view, _ = view.Update(tea.WindowSizeMsg{Width: 42, Height: 80})
	compact := stripANSI(view.View().Content)
	assert.Contains(t, compact, "feature")
	assert.NotContains(t, compact, "Triggers:")
	assert.NotContains(t, compact, "Head:")
	assert.NotContains(t, compact, "Base:")
	assert.Regexp(t, `ID +Va +Ve +Chg +Code +Cmt +Subject`, compact)
	assert.Contains(t, compact, "Va ✓ 1 ▶ 1 ▲ 1 ↷ 1")
	assert.Contains(t, compact, "Ve ✓ 1 ↷ 1")
	assert.Regexp(t, `(?m)^\s+aaa\s+✓\s+✓\s+✓\s+~\s+~\s+First commit`, compact)
	assert.Regexp(t, `(?m)^▸ aab\s+▲\s+↷\s+—\s+\+\s+\+\s+RF: Second`, compact)
	assert.Regexp(t, `(?m)^\s+b\s+↷\s+○\s+═\s+═\s+═\s+Upstream`, compact)
	assert.Regexp(t, `(?m)^\s+c\s+▶\s+○\s+—\s+—\s+—\s+Active change`, compact)
	assert.LessOrEqual(t, lipgloss.Width(compact), 42)
	assert.LessOrEqual(t, lipgloss.Height(compact), 80)

	help := tea.KeyPressMsg{Code: '?', Text: "?"}
	view, _ = view.Update(help)
	expanded := stripANSI(view.View().Content)
	assert.Contains(t, expanded, "quit and stop daemon")
	assert.LessOrEqual(t, lipgloss.Width(expanded), 42)
	assert.LessOrEqual(t, lipgloss.Height(expanded), 80)
	view, _ = view.Update(help)

	branch.Outcomes[1].State = validator.StatePassed{}
	view, _ = view.Update(refreshMsg{branch: branch, verification: verification, daemon: daemon.State{Running: true}})
	assert.Regexp(t, `(?m)^▸ aab\s+✓\s+↷\s+—\s+\+\s+\+\s+RF: Second`, stripANSI(view.View().Content))

	view, _ = view.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	detail := stripANSI(view.View().Content)
	assert.Contains(t, detail, "Feedback")
	assert.Contains(t, detail, "Close")
	assert.NotContains(t, detail, "esc close")
	assert.LessOrEqual(t, lipgloss.Width(detail), 42)
	view, _ = view.Update(tea.KeyPressMsg{Code: tea.KeyEscape})

	view, _ = view.Update(toggle)
	view, _ = view.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	full := stripANSI(view.View().Content)
	assert.Regexp(t, `ID +Va +Ve +Chg +Code +Cmt +Subject`, full)
	assert.Regexp(t, `▸[^\n]+aabbbbb[^\n]+RF: Second commit`, full)
	assert.Regexp(t, `ccccccc +▶[^\n]+Active change`, full)
}

func TestStatusLayoutFollowsTerminalWidth(t *testing.T) {
	branch, verification := sampleStatusData()
	m := NewModel(branch, verification, daemon.State{}, ui.New(true, true))
	view, _ := m.Update(tea.WindowSizeMsg{Width: 83, Height: 24})
	assert.Regexp(t, `ID +Va +Ve +Chg +Code +Cmt +Subject`, stripANSI(view.View().Content))

	view, _ = view.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	view, _ = view.Update(tea.WindowSizeMsg{Width: 84, Height: 24})
	full := stripANSI(view.View().Content)
	assert.Regexp(t, `ID +Va +Ve +Chg +Code +Cmt +Subject`, full)
	assert.Regexp(t, `▸ +bbbbbbb +▲`, full)

	view, _ = view.Update(tea.WindowSizeMsg{Width: 42, Height: 80})
	compact := stripANSI(view.View().Content)
	assert.Regexp(t, `ID +Va +Ve +Chg +Code +Cmt +Subject`, compact)
	assert.Regexp(t, `▸ +b +▲`, compact)
	assert.LessOrEqual(t, lipgloss.Width(compact), 42)

	view, _ = view.Update(tea.KeyPressMsg{Code: 'v', Text: "v"})
	view, _ = view.Update(tea.WindowSizeMsg{Width: 42, Height: 72})
	assert.Contains(t, stripANSI(view.View().Content), "Triggers:")
	view, _ = view.Update(tea.WindowSizeMsg{Width: 56, Height: 72})
	assert.Contains(t, stripANSI(view.View().Content), "Triggers:")

	view, _ = view.Update(tea.WindowSizeMsg{Width: 84, Height: 24})
	view, _ = view.Update(tea.WindowSizeMsg{Width: 56, Height: 72})
	assert.Regexp(t, `ID +Va +Ve +Chg +Code +Cmt +Subject`, stripANSI(view.View().Content))
}

func TestCompactStatusUsesTerminalWidth(t *testing.T) {
	branch, verification := sampleStatusData()
	newModel := func() model {
		return NewModelWithRepo(branch, verification, daemon.State{}, ui.New(false, true), "/tmp/repo", defaultRefreshInterval)
	}
	toggle := tea.KeyPressMsg{Code: 'v', Text: "v"}

	view, _ := newModel().Update(toggle)
	assert.Equal(t, compactFallbackWidth, lipgloss.Width(view.View().Content), "fallback width until the terminal reports its size")

	for _, width := range []int{42, 100, 160} {
		view, _ := newModel().Update(tea.WindowSizeMsg{Width: width, Height: 40})
		if !prefersCompact(width) {
			view, _ = view.Update(toggle)
		}
		assert.Equal(t, width, lipgloss.Width(view.View().Content), "compact view in a %d-column terminal", width)
	}
}

func TestHoldHashKeyTemporarilyReplacesChangeIDs(t *testing.T) {
	for _, layout := range []struct {
		name   string
		change string
		hash   string
	}{
		{name: "full", change: "I0123456", hash: "aaaaaaa"},
		{name: "compact", change: "I0", hash: "aa"},
	} {
		t.Run(layout.name, func(t *testing.T) {
			branch, verification := sampleStatusData()
			branch.Snapshot.Stacks = []commitstack.Stack{
				{Tip: branch.Outcomes[0].Hash, ChangeID: "I0123456789"},
			}
			m := NewModel(branch, verification, daemon.State{}, ui.New(true, true))
			view, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
			if layout.name == "compact" {
				view, _ = view.Update(tea.KeyPressMsg{Code: 'v', Text: "v"})
			}
			initial := stripANSI(view.View().Content)
			assert.Regexp(t, `▸ +`+layout.change+` +✓`, initial)
			subjectHeader := regexp.MustCompile(`(?m)^.*Subject`)
			initialHeader := subjectHeader.FindString(initial)
			require.NotEmpty(t, initialHeader)

			press := tea.KeyPressMsg{Code: 'h', Text: "h"}
			view, _ = view.Update(press)
			assert.Regexp(t, `▸ +`+layout.hash+` +✓`, stripANSI(view.View().Content))
			view, _ = view.Update(press)
			assert.Regexp(t, `▸ +`+layout.change+` +✓`, stripANSI(view.View().Content))

			// Kitty reports disambiguation, event types, and all keys as escapes.
			view, _ = view.Update(tea.KeyboardEnhancementsMsg{Flags: 0b1011})
			view, _ = view.Update(press)
			held := stripANSI(view.View().Content)
			assert.Equal(t, lipgloss.Width(initialHeader), lipgloss.Width(subjectHeader.FindString(held)))
			assert.Regexp(t, `▸ +`+layout.hash+` +✓`, held)
			view, _ = view.Update(tea.KeyReleaseMsg{Code: 'j'})
			assert.Regexp(t, `▸ +`+layout.hash+` +✓`, stripANSI(view.View().Content))
			view, _ = view.Update(tea.KeyReleaseMsg{Code: 'h', Mod: tea.ModShift, Text: "H"})
			assert.Regexp(t, `▸ +`+layout.change+` +✓`, stripANSI(view.View().Content))

			view, _ = view.Update(press)
			view, _ = view.Update(tea.BlurMsg{})
			assert.Regexp(t, `▸ +`+layout.change+` +✓`, stripANSI(view.View().Content))
		})
	}
}

func TestViewOmitsAutoRefreshFooter(t *testing.T) {
	branch, verification := sampleStatusData()
	m := NewModelWithRepo(branch, verification, daemon.State{Running: true}, ui.New(true, true), "/tmp/repo", 250*time.Millisecond)

	plain := stripANSI(m.View().Content)
	assert.NotContains(t, plain, "auto-refresh")
	assert.NotContains(t, plain, "last updated")
}

func TestHelpShowsSymbolAndColumnLegends(t *testing.T) {
	branch, verification := sampleStatusData()
	theme := ui.New(true, true)
	m := NewModelWithRepo(branch, verification, daemon.State{}, theme, "/tmp/repo", defaultRefreshInterval)
	m.triggers = "change, code, commits"
	view, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	view, _ = view.Update(tea.KeyPressMsg{Code: '?', Text: "?"})
	rawHelp := view.View().Content
	assert.Contains(t, rawHelp, theme.ValidationPassed.Render("✓"))
	assert.Contains(t, rawHelp, theme.ValidationFailed.Render("✗"))
	assert.Contains(t, rawHelp, theme.ValidationRunning.Render("▶"))
	assert.Contains(t, rawHelp, theme.VerificationBypassed.Render("↷"))
	help := stripANSI(rawHelp)
	for _, want := range []string{
		"passed/verified", "failed/rejected", "↷ skipped/bypassed",
		"change id", "validation tier n", "validation", "verification",
		"change", "code", "commits",
	} {
		assert.Contains(t, help, want)
	}
	assert.Regexp(t, `(?m).*↑/k.*up.*view.*ID.*change id.*passed/verified`, help)
	assert.NotContains(t, help, "tab/shift+tab")
	assert.NotContains(t, help, "quit (press twice)")
	assert.LessOrEqual(t, lipgloss.Width(help), 120)
	assert.LessOrEqual(t, lipgloss.Height(help), 30)

	view, _ = view.Update(tea.KeyPressMsg{Code: '?', Text: "?"})
	view, _ = view.Update(tea.WindowSizeMsg{Width: 42, Height: 80})
	view, _ = view.Update(tea.KeyPressMsg{Code: '?', Text: "?"})
	compact := stripANSI(view.View().Content)
	assert.Contains(t, compact, "Symbols:")
	assert.Contains(t, compact, "Columns:")
	assert.LessOrEqual(t, lipgloss.Width(compact), 42)
	assert.LessOrEqual(t, lipgloss.Height(compact), 80)
}

func TestDaemonControlsAppearOnlyInExpandedHelp(t *testing.T) {
	branch, verification := sampleStatusData()
	m := NewModel(branch, verification, daemon.State{Running: true}, ui.New(true, true))
	next, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	assert.NotContains(t, next.View().Content, "pause/resume")
	assert.NotContains(t, next.View().Content, "stop validation")

	next, _ = next.Update(tea.KeyPressMsg{Code: '?', Text: "?"})
	help := next.View().Content
	assert.Contains(t, help, "pause/resume")
	assert.Contains(t, help, "stop validation")
	assert.LessOrEqual(t, lipgloss.Height(help), 30)
}

func TestFeedbackGoToEnd(t *testing.T) {
	branch, verification := sampleStatusData()
	for _, key := range []tea.KeyPressMsg{{Code: 'G', Text: "G"}, {Code: tea.KeyEnd}} {
		t.Run(key.String(), func(t *testing.T) {
			m := NewModel(branch, verification, daemon.State{}, ui.New(false, true))
			m.showDetail = true
			m.detailHash = branch.Outcomes[0].Hash
			m.detailViewport.SetContent(strings.Repeat("Output\n", 30) + "End of feedback")
			assert.NotContains(t, m.View().Content, "End of feedback")

			next, _ := m.Update(key)
			assert.Contains(t, next.View().Content, "End of feedback")
		})
	}
}

func TestHeaderLayout(t *testing.T) {
	branch, verification := sampleStatusData()
	m := NewModelWithRepo(branch, verification, daemon.State{Running: true}, ui.New(true, true), "/tmp/repo", 250*time.Millisecond)
	m.triggers = "code, commits"

	view := m.View()
	assert.Equal(t, "Tillit", view.WindowTitle)

	lines := strings.Split(stripANSI(view.Content), "\n")
	metaIdx, validIdx := -1, -1
	for i, line := range lines {
		if strings.Contains(line, "Branch:") {
			metaIdx = i
		}
		if strings.Contains(line, "Validation:") {
			validIdx = i
		}
	}

	require.Equal(t, 1, metaIdx, "expected branch metadata on the second line")
	require.NotEqual(t, -1, validIdx, "expected validation summary line")
	assert.Equal(t, "Tillit ▶ running", strings.TrimSpace(lines[0]))
	assert.Equal(t, "Triggers: code, commits   Branch: feature   Head: aaaaaaa   Base: 0000000", strings.TrimSpace(lines[metaIdx]))
	assert.Equal(t, strings.Index(lines[metaIdx], "Triggers:"), strings.Index(lines[0], "Tillit"), "Tillit title should align with Triggers")
	assert.Equal(t, metaIdx+2, validIdx, "expected blank line between metadata line and summaries")
	assert.Empty(t, strings.TrimSpace(lines[metaIdx+1]))
}

func TestTableColumnOrderAndExpandedSubject(t *testing.T) {
	branch, verification := sampleStatusData()
	longSubject := "Refactor status table layout so commit subjects use remaining terminal width"
	branch.Outcomes[0].Subject = longSubject
	m := NewModelWithRepo(branch, verification, daemon.State{Running: true}, ui.New(true, true), "/tmp/repo", 250*time.Millisecond)

	resized, _ := m.Update(tea.WindowSizeMsg{Width: 160, Height: 30})
	plain := stripANSI(resized.(model).View().Content)

	var header string
	for line := range strings.SplitSeq(plain, "\n") {
		if strings.Contains(line, "Subject") {
			header = line
			break
		}
	}
	require.NotEmpty(t, header)

	idPos := strings.Index(header, "ID")
	validPos := strings.Index(header, "Va")
	verifPos := strings.Index(header, "Ve")
	chgPos := strings.Index(header, "Chg")
	codePos := strings.Index(header, "Code")
	cmtPos := strings.Index(header, "Cmt")
	subjPos := strings.Index(header, "Subject")
	require.NotEqual(t, -1, idPos)
	assert.Less(t, idPos, validPos)
	assert.Less(t, validPos, verifPos)
	assert.Less(t, verifPos, chgPos)
	assert.Less(t, chgPos, codePos)
	assert.Less(t, codePos, cmtPos)
	assert.Less(t, cmtPos, subjPos)
	assert.Contains(t, plain, longSubject)
	assert.NotContains(t, header, "Validation")
	assert.NotContains(t, header, "Commits")
	assert.Regexp(t, `(?m)aaaaaaa\s+✓\s+✓\s+✓\s+~\s+~`, plain)
	assert.Contains(t, plain, "Warning: Change-Id is missing")
}

func TestTableShowsMostStableStackID(t *testing.T) {
	branch, verification := sampleStatusData()
	branch.Outcomes = append(branch.Outcomes, validator.BranchOutcome{Hash: "ddddddd1111111", Subject: "Empty stack", State: validator.StatePending{}})
	branch.Snapshot.Stacks = []commitstack.Stack{
		{Tip: branch.Outcomes[0].Hash, Key: branch.Outcomes[0].Hash, ChangeID: "I0123456789abcdef0123456789abcdef01234567", PatchHash: "v2:9876543210"},
		{Tip: branch.Outcomes[1].Hash, Key: branch.Outcomes[1].Hash, PatchHash: "v2:fedcba9876543210"},
		{Tip: branch.Outcomes[2].Hash, Key: "ccccccc1111111..ddddddd1111111"},
	}
	m := NewModel(branch, verification, daemon.State{}, ui.New(false, true))
	view := stripANSI(m.View().Content)
	assert.Contains(t, view, "I0123456")
	assert.NotContains(t, view, "v2:9876543")
	assert.Contains(t, view, "v2:fedcba9")
	assert.Contains(t, view, "ccccccc..ddddddd")
	assert.NotContains(t, view, "fixup commits to squash")
}

func TestTableShowsFixupMarkerOnID(t *testing.T) {
	branch, verification := sampleStatusData()
	branch.Snapshot.Stacks = []commitstack.Stack{
		{
			Tip:      branch.Outcomes[0].Hash,
			Key:      "11111111111111.." + branch.Outcomes[0].Hash,
			ChangeID: "I0123456789abcdef0123456789abcdef01234567",
			Commits:  []string{"11111111111111", "22222222222222", branch.Outcomes[0].Hash},
		},
		{
			Tip:       branch.Outcomes[1].Hash,
			Key:       branch.Outcomes[1].Hash,
			PatchHash: "v2:fedcba9876543210",
			Commits:   []string{branch.Outcomes[1].Hash},
		},
	}

	m := NewModelWithRepo(branch, verification, daemon.State{Running: true}, ui.New(true, true), "/tmp/repo", 250*time.Millisecond)
	view := stripANSI(m.View().Content)

	var row0, row1 string
	for line := range strings.SplitSeq(view, "\n") {
		if strings.Contains(line, "First commit") {
			row0 = line
		}
		if strings.Contains(line, "Second commit") {
			row1 = line
		}
	}
	require.NotEmpty(t, row0)
	require.NotEmpty(t, row1)

	assert.Contains(t, row0, "I0123456 +2")
	assert.NotContains(t, row0, "+2 First commit")
	assert.NotContains(t, row1, "+2")
	index0 := strings.Index(row0, "✓")
	index1 := strings.Index(row1, "▲")
	require.NotEqual(t, -1, index0)
	require.NotEqual(t, -1, index1)
	assert.Equal(t, lipgloss.Width(row0[:index0]), lipgloss.Width(row1[:index1]), "ID width should accommodate +N without shifting columns")
	assert.Contains(t, view, "Note: 1 stack has fixup commits to squash (+N in ID).")
}

func TestViewShowsDaemonNeedsRestart(t *testing.T) {
	branch, verification := sampleStatusData()

	synced := NewModelWithRepo(branch, verification, daemon.State{Running: true}, ui.New(true, true), "/tmp/repo", 250*time.Millisecond)
	assert.NotContains(t, stripANSI(synced.View().Content), "(needs restart)")

	stale := NewModelWithRepo(branch, verification, daemon.State{Running: true, NeedsRestart: true}, ui.New(true, true), "/tmp/repo", 250*time.Millisecond)
	assert.Contains(t, stripANSI(stale.View().Content), "▶ running (needs restart)")
}

func setupFailedRepo(t *testing.T) (string, validator.BranchResult) {
	t.Helper()
	gittest.WithSetenvEnviron(t)
	dir := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(dir, "missing"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	runGit := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "git %v: %s", args, string(out))
		return strings.TrimSpace(string(out))
	}
	runGit("init", "-b", "feature")
	runGit("config", "user.name", "Test")
	runGit("config", "user.email", "test@example.com")
	writeCfg := func(cmd []string) {
		t.Helper()
		data, err := json.Marshal(map[string]any{"validate": map[string]any{"command": cmd}})
		require.NoError(t, err)
		cfgPath := filepath.Join(dir, ".tillit", "config.json")
		require.NoError(t, os.MkdirAll(filepath.Dir(cfgPath), 0o755))
		require.NoError(t, os.WriteFile(cfgPath, data, 0o644))
		runGit("add", ".tillit/config.json")
	}
	writeCfg([]string{"sh", "-c", "exit 0"})
	runGit("commit", "-m", "base")
	base := runGit("rev-parse", "HEAD")
	runGit("update-ref", "refs/remotes/origin/main", base)
	runGit("config", "branch.feature.remote", ".")
	runGit("config", "branch.feature.merge", "refs/remotes/origin/main")

	runGit("commit", "--allow-empty", "-m", "passes")
	writeCfg([]string{"sh", "-c", "exit 1"})
	runGit("commit", "-m", "fails")

	branch, err := validator.ValidateBranch(t.Context(), dir)
	require.NoError(t, err)
	require.Len(t, branch.Outcomes, 3)
	require.Equal(t, validator.StatePassed{}, branch.Outcomes[0].State)
	require.Equal(t, validator.StatePassed{}, branch.Outcomes[1].State)
	require.Equal(t, validator.StateFailed{}, branch.Outcomes[2].State)
	return dir, branch
}

func TestRetryKeyResetsValidationToPending(t *testing.T) {
	dir, branch := setupFailedRepo(t)
	verification := verifier.BranchResult{Snapshot: branch.Snapshot}
	m := NewModelWithRepo(branch, verification, daemon.State{Running: true}, ui.New(true, true), dir, 250*time.Millisecond)

	assert.Contains(t, stripANSI(m.View().Content), "Retry")
	assert.NotContains(t, stripANSI(m.View().Content), "r retry")

	// Pressing r on the passed base commit (cursor 0) resets it to pending.
	staleGen := m.refreshGen
	staleBranch := branch
	next, cmd := m.Update(tea.KeyPressMsg{Code: 'r', Text: "r"})
	require.NotNil(t, cmd)
	m = next.(model)
	next, _ = m.Update(cmd())
	m = next.(model)

	// A stale refresh that started before retry must not revert the row to passed.
	next, _ = m.Update(refreshMsg{gen: staleGen, branch: staleBranch, verification: verification, daemon: daemon.State{Running: true}})
	m = next.(model)
	require.Equal(t, validator.StatePending{}, m.branch.Outcomes[0].State)

	// Move to the failed commit (cursor 2) and press r.
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m = next.(model)
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m = next.(model)
	next, cmd = m.Update(tea.KeyPressMsg{Code: 'r', Text: "r"})
	require.NotNil(t, cmd)
	m = next.(model)

	msg := cmd()
	next, _ = m.Update(msg)
	m = next.(model)

	view := stripANSI(m.View().Content)
	assert.Contains(t, view, "1 passed, 0 failed, 2 pending")
	assert.Contains(t, view, "○")
	assert.NotContains(t, view, "✗")

	report, err := validator.ReportBranch(t.Context(), dir)
	require.NoError(t, err)
	require.Equal(t, validator.StatePending{}, report.Outcomes[0].State)
	require.Equal(t, validator.StatePassed{}, report.Outcomes[1].State)
	require.Equal(t, validator.StatePending{}, report.Outcomes[2].State)
}

func TestSkipKeyUpdatesOnlyTheSelectedChange(t *testing.T) {
	dir, _ := setupFailedRepo(t)
	initial := fetchStatusMsg(t.Context(), dir)
	require.NoError(t, initial.fetchErr)
	m := NewModelWithRepo(initial.branch, initial.verification, daemon.State{}, ui.New(true, true), dir, defaultRefreshInterval)
	assert.Contains(t, stripANSI(m.View().Content), "Skip")
	assert.NotContains(t, stripANSI(m.View().Content), "s skip")
	next, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	next, _ = next.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	next, cmd := next.Update(tea.KeyPressMsg{Code: 's', Text: "s"})
	require.NotNil(t, cmd)
	next, _ = next.Update(cmd())
	m = next.(model)
	require.NoError(t, m.fetchErr)
	assert.Equal(t, validator.StatePassed{}, m.branch.Outcomes[0].State)
	assert.Equal(t, validator.StatePassed{}, m.branch.Outcomes[1].State)
	assert.Equal(t, validator.StateSkipped{}, m.branch.Outcomes[2].State)
	assert.Equal(t, verifier.Skipped, m.verification.Outcomes[2].Result.Status)
	assert.Contains(t, stripANSI(m.View().Content), "1 skipped")
	assert.Contains(t, stripANSI(m.View().Content), "↷")
}

func TestRetryFailedKeyResetsOnlyFailedCommits(t *testing.T) {
	dir, branch := setupFailedRepo(t)
	// Add a second failing commit so multiple failed stacks are reset at once.
	commit := exec.CommandContext(t.Context(), "git", "commit", "--allow-empty", "-m", "second failure")
	commit.Dir = dir
	out, err := commit.CombinedOutput()
	require.NoError(t, err, "git commit: %s", string(out))
	branch, err = validator.ValidateBranchWithOptions(t.Context(), dir, validator.ValidateOptions{Eager: true})
	require.NoError(t, err)
	require.Len(t, branch.Outcomes, 4)
	require.Equal(t, validator.StatePassed{}, branch.Outcomes[0].State)
	require.Equal(t, validator.StatePassed{}, branch.Outcomes[1].State)
	require.Equal(t, validator.StateFailed{}, branch.Outcomes[2].State)
	require.Equal(t, validator.StateFailed{}, branch.Outcomes[3].State)

	verification := verifier.BranchResult{Snapshot: branch.Snapshot}
	m := NewModelWithRepo(branch, verification, daemon.State{Running: true}, ui.New(true, true), dir, 250*time.Millisecond)
	assert.Contains(t, stripANSI(m.View().Content), "Retry Failed")
	assert.NotContains(t, stripANSI(m.View().Content), "R retry failed")

	next, cmd := m.Update(tea.KeyPressMsg{Code: 'R', Text: "R"})
	require.NotNil(t, cmd)
	m = next.(model)
	next, _ = m.Update(cmd())
	m = next.(model)

	view := stripANSI(m.View().Content)
	assert.Contains(t, view, "2 passed, 0 failed, 2 pending")
	assert.NotContains(t, view, "✗")

	report, err := validator.ReportBranch(t.Context(), dir)
	require.NoError(t, err)
	require.Equal(t, validator.StatePassed{}, report.Outcomes[0].State)
	require.Equal(t, validator.StatePassed{}, report.Outcomes[1].State)
	require.Equal(t, validator.StatePending{}, report.Outcomes[2].State)
	require.Equal(t, validator.StatePending{}, report.Outcomes[3].State)

	// Pressing R when no commits are failed is a no-op.
	_, cmd = m.Update(tea.KeyPressMsg{Code: 'R', Text: "R"})
	assert.Nil(t, cmd)
}

func TestCtrlRRetriesAllChangesWithoutHelpEntry(t *testing.T) {
	dir, branch := setupFailedRepo(t)
	verification := verifier.BranchResult{Snapshot: branch.Snapshot}
	m := NewModelWithRepo(branch, verification, daemon.State{Running: true}, ui.New(true, true), dir, 250*time.Millisecond)

	plain := stripANSI(m.View().Content)
	assert.NotContains(t, plain, "ctrl+r")
	assert.NotContains(t, plain, "retry all")

	next, _ := m.Update(tea.KeyPressMsg{Code: '?', Text: "?"})
	expanded := stripANSI(next.View().Content)
	assert.NotContains(t, expanded, "ctrl+r")
	assert.NotContains(t, expanded, "retry all")
	next, _ = next.Update(tea.KeyPressMsg{Code: '?', Text: "?"})

	next, cmd := next.Update(tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl})
	require.NotNil(t, cmd)
	m = next.(model)
	next, _ = m.Update(cmd())
	m = next.(model)
	require.NoError(t, m.fetchErr)
	require.Len(t, m.branch.Outcomes, 3)
	for _, outcome := range m.branch.Outcomes {
		assert.Equal(t, validator.StatePending{}, outcome.State)
		for _, tier := range outcome.Tiers {
			assert.Equal(t, validator.StatePending{}, tier.State)
		}
	}

	report, err := validator.ReportBranch(t.Context(), dir)
	require.NoError(t, err)
	for _, outcome := range report.Outcomes {
		assert.Equal(t, validator.StatePending{}, outcome.State)
	}
}

func TestRetryFailedButtonAppearsOnlyWhenACommitFailed(t *testing.T) {
	branch, verification := sampleStatusData()
	newModel := func(branch validator.BranchResult) model {
		m := NewModelWithRepo(branch, verification, daemon.State{Running: true}, ui.New(false, true), "/tmp/repo", defaultRefreshInterval)
		m.pullRequest = readyPullRequest()
		m.syncMainButtons()
		next, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
		return next.(model)
	}

	noFailures := stripANSI(newModel(branch).View().Content)
	assert.NotContains(t, noFailures, "Retry Failed")
	assert.Contains(t, noFailures, "[Feedback] [Retry] [Skip] [Merge] [View] [Hashes]")

	branch.Outcomes[1].State = validator.StateFailed{}
	withFailure := stripANSI(newModel(branch).View().Content)
	assert.Contains(t, withFailure, "[Skip] | [Retry Failed] [Merge] [View] [Hashes]")
}

func TestRetryKeyWorksFromDetailPopover(t *testing.T) {
	dir, branch := setupFailedRepo(t)
	verification := verifier.BranchResult{Snapshot: branch.Snapshot}
	m := NewModelWithRepo(branch, verification, daemon.State{Running: true}, ui.New(true, true), dir, 250*time.Millisecond)

	// Select the failed commit (cursor 2) and open the feedback detail pop-over.
	next, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m = next.(model)
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m = next.(model)
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = next.(model)
	require.True(t, m.showDetail)
	assert.Contains(t, stripANSI(m.View().Content), "Retry")
	assert.NotContains(t, stripANSI(m.View().Content), "r retry")

	// Press r inside the pop-over.
	next, cmd := m.Update(tea.KeyPressMsg{Code: 'r', Text: "r"})
	require.NotNil(t, cmd)
	m = next.(model)

	next, _ = m.Update(cmd())
	m = next.(model)

	assert.False(t, m.showDetail)
	view := stripANSI(m.View().Content)
	assert.Contains(t, view, "2 passed, 0 failed, 1 pending")
	assert.Contains(t, view, "○")
	assert.NotContains(t, view, "✗")
}

type fakeController struct {
	paused    bool
	running   bool
	stopCalls int
}

func (f *fakeController) Paused() bool { return f.paused }

func (f *fakeController) StopValidation() bool {
	if !f.running {
		return false
	}
	f.stopCalls++
	f.running = false
	f.paused = true
	return true
}

func (f *fakeController) TogglePause() bool {
	f.paused = !f.paused
	return f.paused
}

func TestModelPauseAndStopControls(t *testing.T) {
	branch, verif := sampleStatusData()
	theme := ui.New(false, true)
	m := NewModel(branch, verif, daemon.State{Running: true}, theme)
	ctrl := &fakeController{running: true}
	m.setController(ctrl)

	require.Contains(t, m.View().Content, "Tillit running")

	next, _ := m.Update(tea.KeyPressMsg{Code: 'p', Text: "p"})
	m = next.(model)
	require.True(t, ctrl.paused)
	require.Contains(t, m.View().Content, "Tillit paused")

	next, _ = m.Update(tea.KeyPressMsg{Code: 'p', Text: "p"})
	m = next.(model)
	require.False(t, ctrl.paused)
	require.Contains(t, m.View().Content, "Tillit running")

	next, _ = m.Update(tea.KeyPressMsg{Code: 'S', Text: "S"})
	m = next.(model)
	require.Equal(t, 1, ctrl.stopCalls)
	require.True(t, ctrl.paused)
	require.Contains(t, m.View().Content, "Tillit paused")
}

func TestQuitAndStopWorksWithAndWithoutInProcessController(t *testing.T) {
	branch, verif := sampleStatusData()
	theme := ui.New(false, true)
	cases := []struct {
		name string
		ctrl daemonController
	}{
		{name: "external daemon"},
		{name: "in-process daemon", ctrl: &fakeController{running: true}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := NewModel(branch, verif, daemon.State{Running: true}, theme)
			m.setController(tc.ctrl)

			assert.True(t, m.keys.QuitAndStop.Enabled())
			next, cmd := m.Update(tea.KeyPressMsg{Code: 'Q', Text: "Q"})
			got := next.(model)
			assert.True(t, got.quitting)
			assert.True(t, got.stopDaemon)
			require.NotNil(t, cmd)
			assert.Equal(t, tea.QuitMsg{}, cmd())
		})
	}
}

func TestTableMarksBaseCommit(t *testing.T) {
	branch, verif := sampleStatusData()
	branch.Outcomes[0].Base = true
	m := NewModel(branch, verif, daemon.State{}, ui.New(true, true))
	view := stripANSI(m.View().Content)
	assert.NotContains(t, view, "aaaaaaa base")
	var baseRow string
	for line := range strings.SplitSeq(view, "\n") {
		if strings.Contains(line, "First commit") {
			baseRow = line
		}
	}
	require.NotEmpty(t, baseRow)
	assert.GreaterOrEqual(t, strings.Count(baseRow, "═"), 3)
	assert.Contains(t, view, "Second commit")
}

func TestFormatFeedbackShowsBaseFailureNote(t *testing.T) {
	theme := ui.New(false, true)
	baseFailed := validator.BranchOutcome{
		Hash: "aaaaaaa0000000", Base: true, Subject: "upstream", State: validator.StateFailed{}, Error: "validation command failed",
	}
	rendered := formatFeedback(baseFailed, theme)
	assert.Contains(t, rendered, "(base)")
	assert.Contains(t, rendered, "cannot be amended")
	assert.Contains(t, rendered, "first in Git history")

	featureFailed := validator.BranchOutcome{
		Hash: "bbbbbbb0000000", Subject: "feature", State: validator.StateFailed{}, Error: "validation command failed",
	}
	assert.NotContains(t, formatFeedback(featureFailed, theme), "cannot be amended")
}

func TestDetailStreamsLiveLogAndTransitionsToFinalFeedback(t *testing.T) {
	dir, finalBranch := setupFailedRepo(t)
	hash := finalBranch.Outcomes[0].Hash
	livePath := filepath.Join(dir, ".git", "tillit", "live", hash+".log")
	require.NoError(t, os.MkdirAll(filepath.Dir(livePath), 0o700))
	require.NoError(t, os.WriteFile(livePath, []byte("streaming line 1\n"), 0o600))

	runningBranch := finalBranch
	runningBranch.Outcomes = slices.Clone(finalBranch.Outcomes)
	runningBranch.Outcomes[0].State = validator.StateRunning{}

	verification := verifier.BranchResult{Snapshot: runningBranch.Snapshot}
	m := NewModelWithRepo(runningBranch, verification, daemon.State{Running: true}, ui.New(false, true), dir, 250*time.Millisecond)

	next, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.NotNil(t, cmd)
	m = next.(model)
	require.True(t, m.showDetail)
	require.True(t, m.detailLive)

	next, cmd = m.Update(cmd())
	require.NotNil(t, cmd)
	m = next.(model)
	view := m.View().Content
	assert.Contains(t, view, "(live · following)")
	assert.Contains(t, view, "streaming line 1")

	require.NoError(t, os.WriteFile(livePath, []byte("streaming line 1\nstreaming line 2\n"), 0o600))
	next, _ = m.Update(fetchLiveLogCmd(dir, hash, m.detailGen)())
	m = next.(model)
	assert.Contains(t, m.View().Content, "streaming line 2")

	// When validation finishes, refresh switches the overlay from live log to final feedback.
	next, _ = m.Update(refreshMsg{
		gen:          m.refreshGen,
		branch:       finalBranch,
		verification: verification,
		daemon:       daemon.State{Running: true},
	})
	m = next.(model)
	assert.False(t, m.detailLive)
	assert.True(t, m.detailLoading)

	next, _ = m.Update(fetchFeedbackCmd(dir, hash)())
	m = next.(model)
	view = m.View().Content
	assert.False(t, m.detailLoading)
	assert.NotContains(t, view, "(live")
	assert.Contains(t, view, "validation: passed")
}

func TestDetailLiveLogFollowPausesOnScrollAndResumesAtBottom(t *testing.T) {
	branch, verification := sampleStatusData()
	branch.Outcomes[0].State = validator.StateRunning{}
	hash := branch.Outcomes[0].Hash

	m := NewModelWithRepo(branch, verification, daemon.State{Running: true}, ui.New(false, true), "/tmp/repo", 250*time.Millisecond)
	next, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = next.(model)
	require.True(t, m.detailLive)
	require.True(t, m.detailFollow)

	// Stream enough lines to overflow the viewport; follow mode keeps the bottom visible.
	initial := strings.Repeat("output line\n", 30) + "latest-before-scroll\n"
	next, _ = m.Update(liveLogMsg{
		gen:  m.detailGen,
		hash: hash,
		log:  validator.LiveLog{Output: initial, Active: true},
	})
	m = next.(model)
	view := m.View().Content
	assert.Contains(t, view, "(live · following)")
	assert.Contains(t, view, "latest-before-scroll")

	// Scrolling up pauses follow mode so new lines do not jump the viewport.
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	m = next.(model)
	assert.False(t, m.detailFollow)
	assert.Contains(t, m.View().Content, "(live · paused)")

	more := initial + strings.Repeat("more output\n", 10) + "latest-while-paused\n"
	next, _ = m.Update(liveLogMsg{
		gen:  m.detailGen,
		hash: hash,
		log:  validator.LiveLog{Output: more, Active: true},
	})
	m = next.(model)
	assert.NotContains(t, m.View().Content, "latest-while-paused")

	// Pressing G jumps to the bottom and resumes follow mode.
	next, _ = m.Update(tea.KeyPressMsg{Code: 'G', Text: "G"})
	m = next.(model)
	assert.True(t, m.detailFollow)
	view = m.View().Content
	assert.Contains(t, view, "(live · following)")
	assert.Contains(t, view, "latest-while-paused")

	final := more + "latest-after-resume\n"
	next, _ = m.Update(liveLogMsg{
		gen:  m.detailGen,
		hash: hash,
		log:  validator.LiveLog{Output: final, Active: true},
	})
	m = next.(model)
	assert.Contains(t, m.View().Content, "latest-after-resume")

	// When validation finishes while following, final feedback stays at the bottom.
	finishedBranch := branch
	finishedBranch.Outcomes = slices.Clone(branch.Outcomes)
	finishedBranch.Outcomes[0].State = validator.StatePassed{}
	next, _ = m.Update(refreshMsg{
		gen:          m.refreshGen,
		branch:       finishedBranch,
		verification: verification,
		daemon:       daemon.State{Running: true},
	})
	m = next.(model)
	assert.False(t, m.detailLive)

	finishedOutcome := finishedBranch.Outcomes[0]
	finishedOutcome.Evidence = new(validator.Evidence{
		Command: []string{"go", "test", "./..."},
		Output:  strings.Repeat("output line\n", 30) + "final-bottom-line\n",
	})
	next, _ = m.Update(feedbackMsg{hash: hash, outcome: finishedOutcome})
	m = next.(model)
	assert.False(t, m.detailFollow)
	assert.Contains(t, m.View().Content, "final-bottom-line")
}

func TestSquashKeyAvailability(t *testing.T) {
	fixupStacks := []commitstack.Stack{
		{Key: "base", Tip: "00000000000000", Commits: []string{"00000000000000"}},
		{Key: "stack1", Tip: "bbbbbbb2222222", Commits: []string{"aaaaaaa1111111", "bbbbbbb2222222"}},
	}
	plainStacks := []commitstack.Stack{
		{Key: "base", Tip: "00000000000000", Commits: []string{"00000000000000"}},
		{Key: "stack1", Tip: "aaaaaaa1111111", Commits: []string{"aaaaaaa1111111"}},
	}

	cases := []struct {
		name      string
		stacks    []commitstack.Stack
		states    []validator.State
		rebasing  bool
		available bool
	}{
		{
			name:      "all passed with fixup",
			stacks:    fixupStacks,
			states:    []validator.State{validator.StatePassed{}, validator.StatePassed{}},
			available: true,
		},
		{
			name:      "passed and skipped with fixup",
			stacks:    fixupStacks,
			states:    []validator.State{validator.StateSkipped{}, validator.StatePassed{}},
			available: true,
		},
		{
			name:      "all passed without fixup",
			stacks:    plainStacks,
			states:    []validator.State{validator.StatePassed{}, validator.StatePassed{}},
			available: false,
		},
		{
			name:      "failed commit with fixup",
			stacks:    fixupStacks,
			states:    []validator.State{validator.StatePassed{}, validator.StateFailed{}},
			available: false,
		},
		{
			name:      "running commit with fixup",
			stacks:    fixupStacks,
			states:    []validator.State{validator.StatePassed{}, validator.StateRunning{}},
			available: false,
		},
		{
			name:      "pending commit with fixup",
			stacks:    fixupStacks,
			states:    []validator.State{validator.StatePassed{}, validator.StatePending{}},
			available: false,
		},
		{
			name:      "error commit with fixup",
			stacks:    fixupStacks,
			states:    []validator.State{validator.StatePassed{}, validator.StateError{}},
			available: false,
		},
		{
			name:      "rebasing with fixup",
			stacks:    fixupStacks,
			states:    []validator.State{validator.StatePassed{}, validator.StatePassed{}},
			rebasing:  true,
			available: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			branch := validator.BranchResult{
				Snapshot: commitstack.Snapshot{
					Branch: "feature",
					Head:   "bbbbbbb2222222",
					Base:   "00000000000000",
					Stacks: tc.stacks,
				},
				Outcomes: []validator.BranchOutcome{
					{Hash: "00000000000000", Subject: "base", Base: true, State: tc.states[0]},
					{Hash: "bbbbbbb2222222", Subject: "feature", State: tc.states[1]},
				},
			}
			m := NewModelWithRepo(branch, verifier.BranchResult{Snapshot: branch.Snapshot}, daemon.State{Running: true, Rebasing: tc.rebasing}, ui.New(false, true), "/tmp/repo", defaultRefreshInterval)
			next, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 24})
			view := stripANSI(next.View().Content)
			_, cmd := next.Update(tea.KeyPressMsg{Code: 'A', Text: "A"})
			if tc.available {
				assert.Contains(t, view, "[Squash]")
				assert.NotNil(t, cmd)
			} else {
				assert.NotContains(t, view, "[Squash]")
				assert.Nil(t, cmd)
			}
		})
	}
}

func TestSquashKeyTracksStateTransitions(t *testing.T) {
	branch := validator.BranchResult{
		Snapshot: commitstack.Snapshot{
			Branch: "feature",
			Head:   "bbbbbbb2222222",
			Base:   "00000000000000",
			Stacks: []commitstack.Stack{
				{Key: "base", Tip: "00000000000000", Commits: []string{"00000000000000"}},
				{Key: "stack1", Tip: "bbbbbbb2222222", Commits: []string{"aaaaaaa1111111", "bbbbbbb2222222"}},
			},
		},
		Outcomes: []validator.BranchOutcome{
			{Hash: "00000000000000", Subject: "base", Base: true, State: validator.StatePassed{}},
			{Hash: "bbbbbbb2222222", Subject: "feature", State: validator.StateRunning{}},
		},
	}
	verification := verifier.BranchResult{Snapshot: branch.Snapshot}
	m := NewModelWithRepo(branch, verification, daemon.State{Running: true}, ui.New(false, true), "/tmp/repo", defaultRefreshInterval)
	next, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 24})
	assert.NotContains(t, stripANSI(next.View().Content), "[Squash]")

	// Becoming passed enables A.
	passedBranch := branch
	passedBranch.Outcomes = slices.Clone(branch.Outcomes)
	passedBranch.Outcomes[1].State = validator.StatePassed{}
	next, _ = next.Update(refreshMsg{branch: passedBranch, verification: verification, daemon: daemon.State{Running: true}})
	assert.Contains(t, stripANSI(next.View().Content), "[Squash]")

	// Retrying a commit resets it to pending and disables A.
	next, _ = next.Update(retryMsg{hash: "bbbbbbb2222222", resetValidation: true})
	assert.NotContains(t, stripANSI(next.View().Content), "[Squash]")
}

func TestSquashErrorPersistsAcrossRefreshesUntilHeadChanges(t *testing.T) {
	branch := validator.BranchResult{
		Snapshot: commitstack.Snapshot{
			Branch: "feature",
			Head:   "bbbbbbb2222222",
			Base:   "00000000000000",
			Stacks: []commitstack.Stack{
				{Key: "base", Tip: "00000000000000", Commits: []string{"00000000000000"}},
				{Key: "stack1", Tip: "bbbbbbb2222222", Commits: []string{"aaaaaaa1111111", "bbbbbbb2222222"}},
			},
		},
		Outcomes: []validator.BranchOutcome{
			{Hash: "00000000000000", Subject: "base", Base: true, State: validator.StatePassed{}},
			{Hash: "bbbbbbb2222222", Subject: "feature", State: validator.StatePassed{}},
		},
	}
	verification := verifier.BranchResult{Snapshot: branch.Snapshot}
	m := NewModelWithRepo(branch, verification, daemon.State{Running: true}, ui.New(false, true), "/tmp/repo", defaultRefreshInterval)

	status := refreshMsg{branch: branch, verification: verification, daemon: daemon.State{Running: true}}
	next, _ := m.Update(squashMsg{status: status, err: errors.New("exit status 128")})
	assert.Contains(t, next.View().Content, "squash error: squash fixups: exit status 128")

	// Periodic refresh with the same HEAD must not hide the error.
	updated := next.(model)
	status.gen = updated.refreshGen
	next, _ = updated.Update(status)
	assert.Contains(t, next.View().Content, "squash error: squash fixups: exit status 128")

	// Once HEAD changes, the stale squash error clears.
	rebased := branch
	rebased.Snapshot.Head = "ccccccc3333333"
	next, _ = next.Update(refreshMsg{gen: next.(model).refreshGen, branch: rebased, verification: verification, daemon: daemon.State{Running: true}})
	assert.NotContains(t, next.View().Content, "squash error:")
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func setupPassedFixupRepo(t *testing.T) (string, validator.BranchResult) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(dir, "missing"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_SEQUENCE_EDITOR", "true")
	t.Setenv("GIT_EDITOR", "true")
	runGit := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "git %v: %s", args, string(out))
		return strings.TrimSpace(string(out))
	}
	runGit("init", "-b", "feature")
	runGit("config", "user.name", "Test")
	runGit("config", "user.email", "test@example.com")

	data, err := json.Marshal(map[string]any{"validate": map[string]any{"command": []string{"sh", "-c", "exit 0"}}})
	require.NoError(t, err)
	cfgPath := filepath.Join(dir, ".tillit", "config.json")
	require.NoError(t, os.MkdirAll(filepath.Dir(cfgPath), 0o755))
	require.NoError(t, os.WriteFile(cfgPath, data, 0o644))
	runGit("add", ".tillit/config.json")
	runGit("commit", "-m", "base")
	base := runGit("rev-parse", "HEAD")
	runGit("update-ref", "refs/remotes/origin/main", base)
	runGit("config", "branch.feature.remote", ".")
	runGit("config", "branch.feature.merge", "refs/remotes/origin/main")

	require.NoError(t, os.WriteFile(filepath.Join(dir, "a.txt"), []byte("v1\n"), 0o644))
	runGit("add", "a.txt")
	runGit("commit", "-m", "add a")
	target := runGit("rev-parse", "HEAD")

	require.NoError(t, os.WriteFile(filepath.Join(dir, "a.txt"), []byte("v2\n"), 0o644))
	runGit("add", "a.txt")
	runGit("commit", "--fixup", target)

	branch, err := validator.ValidateBranch(t.Context(), dir)
	require.NoError(t, err)
	require.Len(t, branch.Outcomes, 2)
	require.Equal(t, validator.StatePassed{}, branch.Outcomes[0].State)
	require.Equal(t, validator.StatePassed{}, branch.Outcomes[1].State)
	return dir, branch
}

func TestSquashKeyRunsInteractiveAutosquashRebase(t *testing.T) {
	dir, branch := setupPassedFixupRepo(t)
	t.Setenv("GIT_SEQUENCE_EDITOR", "")
	require.NoError(t, os.Unsetenv("GIT_SEQUENCE_EDITOR"))
	t.Setenv("GIT_EDITOR", "false")
	m := NewModelWithRepo(branch, verifier.BranchResult{Snapshot: branch.Snapshot}, daemon.State{Running: true}, ui.New(false, true), dir, time.Hour)

	out := new(syncBuffer)
	p := tea.NewProgram(m,
		tea.WithContext(t.Context()),
		tea.WithInput(nil),
		tea.WithOutput(out),
		tea.WithWindowSize(120, 24),
	)
	type runResult struct {
		model tea.Model
		err   error
	}
	done := make(chan runResult, 1)
	go func() {
		finalModel, err := p.Run()
		done <- runResult{model: finalModel, err: err}
	}()

	p.Send(tea.KeyPressMsg{Code: 'A', Text: "A"})

	require.Eventually(t, func() bool {
		cmd := exec.CommandContext(t.Context(), "git", "rev-list", "--count", "refs/remotes/origin/main..HEAD")
		cmd.Dir = dir
		raw, err := cmd.CombinedOutput()
		if err != nil {
			return false
		}
		if strings.TrimSpace(string(raw)) != "1" {
			return false
		}
		headCmd := exec.CommandContext(t.Context(), "git", "rev-parse", "HEAD")
		headCmd.Dir = dir
		headRaw, err := headCmd.CombinedOutput()
		if err != nil {
			return false
		}
		return strings.Contains(stripANSI(out.String()), ui.ShortHash(strings.TrimSpace(string(headRaw))))
	}, squashTimeout, 25*time.Millisecond, "expected TUI to refresh after squashing fixups")

	p.Send(tea.KeyPressMsg{Code: 'q', Text: "q"})
	res := <-done
	require.NoError(t, res.err)

	final := res.model.(model)
	require.NoError(t, final.squashErr)
	assert.False(t, final.keys.Squash.Enabled())

	cmd := exec.CommandContext(t.Context(), "git", "rev-list", "--count", "refs/remotes/origin/main..HEAD")
	cmd.Dir = dir
	raw, err := cmd.CombinedOutput()
	require.NoError(t, err, "git rev-list: %s", string(raw))
	assert.Equal(t, "1", strings.TrimSpace(string(raw)))

	content, err := os.ReadFile(filepath.Join(dir, "a.txt"))
	require.NoError(t, err)
	assert.Equal(t, "v2\n", string(content))
}

func TestSquashKeyReportsRebaseFailure(t *testing.T) {
	dir, branch := setupPassedFixupRepo(t)
	t.Setenv("GIT_SEQUENCE_EDITOR", "false")
	m := NewModelWithRepo(branch, verifier.BranchResult{Snapshot: branch.Snapshot}, daemon.State{Running: true}, ui.New(false, true), dir, time.Hour)

	out := new(syncBuffer)
	p := tea.NewProgram(m,
		tea.WithContext(t.Context()),
		tea.WithInput(nil),
		tea.WithOutput(out),
		tea.WithWindowSize(120, 24),
	)
	type runResult struct {
		model tea.Model
		err   error
	}
	done := make(chan runResult, 1)
	go func() {
		finalModel, err := p.Run()
		done <- runResult{model: finalModel, err: err}
	}()

	p.Send(tea.KeyPressMsg{Code: 'A', Text: "A"})

	require.Eventually(t, func() bool {
		return strings.Contains(stripANSI(out.String()), "squash error:")
	}, squashTimeout, 25*time.Millisecond, "expected TUI to display squash error when git rebase fails")

	p.Send(tea.KeyPressMsg{Code: 'q', Text: "q"})
	res := <-done
	require.NoError(t, res.err)
	assert.Error(t, res.model.(model).squashErr)
}

func findLastRenderedCoords(t *testing.T, content, needle string) (int, int) {
	t.Helper()
	lines := strings.Split(stripANSI(content), "\n")
	for y, line := range slices.Backward(lines) {
		before, _, ok := strings.Cut(line, needle)
		if !ok {
			continue
		}
		return lipgloss.Width(before), y
	}
	require.FailNowf(t, "label not found", "could not find %q in rendered view:\n%s", needle, stripANSI(content))
	return 0, 0
}

func TestMainButtonsTabNavigationAndHelpBehindQuestionMark(t *testing.T) {
	branch, verification := sampleStatusData()
	branch.Snapshot.Stacks = []commitstack.Stack{
		{Tip: branch.Outcomes[0].Hash, ChangeID: "I0123456789"},
	}
	m := NewModelWithRepo(branch, verification, daemon.State{Running: true}, ui.New(false, true), "/tmp/repo", defaultRefreshInterval)
	sized, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = sized.(model)

	view := m.View()
	assert.Equal(t, tea.MouseModeAllMotion, view.MouseMode)
	plain := stripANSI(view.Content)
	assert.Contains(t, plain, "[Feedback] [Retry] [Skip] [View] [Hashes]")
	assert.NotContains(t, plain, "[?]")
	assert.NotContains(t, plain, "[Quit]")
	assert.NotContains(t, plain, "tab/shift+tab")
	assert.NotContains(t, plain, "v view")

	// Shift+Tab wraps directly to the last button (Hashes).
	next, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	m = next.(model)
	assert.Contains(t, m.View().Content, ">[Hashes]<")

	// Space activates the focused Hashes button to toggle hashes on and off.
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	m = next.(model)
	assert.True(t, m.showHashes)
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = next.(model)
	assert.False(t, m.showHashes)

	// '?' key reveals the key map legend.
	next, _ = m.Update(tea.KeyPressMsg{Code: '?', Text: "?"})
	m = next.(model)
	expanded := stripANSI(m.View().Content)
	assert.NotContains(t, expanded, "tab/shift+tab")
	assert.Contains(t, expanded, "quit and stop daemon")

	// Moving left walks back through the buttons to Skip.
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
	next, _ = next.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
	m = next.(model)
	assert.Contains(t, m.View().Content, ">[Skip]<")

	// Esc blurs the button bar back to the table instead of quitting.
	next, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m = next.(model)
	assert.Nil(t, cmd)
	assert.False(t, m.quitting)
	assert.NotContains(t, m.View().Content, ">[")
}

func TestMainButtonsClickAndTapInFullAndCompactLayouts(t *testing.T) {
	for _, tc := range []struct {
		name         string
		colorEnabled bool
		width        int
		height       int
	}{
		{name: "full color", colorEnabled: true, width: 100, height: 30},
		{name: "full plain", colorEnabled: false, width: 100, height: 30},
		{name: "compact wrapped", colorEnabled: true, width: 42, height: 40},
	} {
		t.Run(tc.name, func(t *testing.T) {
			branch, verification := sampleStatusData()
			m := NewModelWithRepo(branch, verification, daemon.State{Running: true}, ui.New(tc.colorEnabled, true), "/tmp/repo", defaultRefreshInterval)
			sized, _ := m.Update(tea.WindowSizeMsg{Width: tc.width, Height: tc.height})
			m = sized.(model)

			// Enable key release support so Hashes button toggle and h push-to-talk coexist.
			enhanced, _ := m.Update(tea.KeyboardEnhancementsMsg{Flags: 0b1011})
			m = enhanced.(model)

			// Click 'Hashes' twice to toggle from ID -> Hash -> ID.
			x, y := findLastRenderedCoords(t, m.View().Content, "Hashes")
			next, _ := m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
			m = next.(model)
			assert.True(t, m.showHashes)
			next, _ = m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
			m = next.(model)
			assert.False(t, m.showHashes)

			// Hover updates state on motion and click on 'View' switches layout.
			wasCompact := m.compact
			x, y = findLastRenderedCoords(t, m.View().Content, "View")
			next, _ = m.Update(tea.MouseMotionMsg{X: x, Y: y})
			m = next.(model)
			assert.Equal(t, btnView, m.mainButtons.HoveredID())

			next, _ = m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
			m = next.(model)
			assert.Equal(t, !wasCompact, m.compact)

			// Click 'Feedback' to open the detail pop-over.
			x, y = findLastRenderedCoords(t, m.View().Content, "Feedback")
			next, _ = m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
			m = next.(model)
			assert.True(t, m.showDetail)
		})
	}
}

func TestMainButtonsAnchoredToBottomOfTerminal(t *testing.T) {
	for _, tc := range []struct {
		name         string
		colorEnabled bool
		width        int
		height       int
	}{
		{name: "full color", colorEnabled: true, width: 100, height: 30},
		{name: "full plain", colorEnabled: false, width: 100, height: 30},
		{name: "compact wrapped", colorEnabled: true, width: 42, height: 40},
	} {
		t.Run(tc.name, func(t *testing.T) {
			branch, verification := sampleStatusData()
			m := NewModelWithRepo(branch, verification, daemon.State{Running: true}, ui.New(tc.colorEnabled, true), "/tmp/repo", defaultRefreshInterval)
			sized, _ := m.Update(tea.WindowSizeMsg{Width: tc.width, Height: tc.height})
			m = sized.(model)

			assertAnchoredBottom := func(view string) {
				t.Helper()
				lines := strings.Split(stripANSI(view), "\n")
				require.Len(t, lines, tc.height)
				assert.Contains(t, lines[tc.height-1], "Hashes")
			}

			assertAnchoredBottom(m.View().Content)

			// Expanding full help keeps the button bar at the bottom and clickable.
			next, _ := m.Update(tea.KeyPressMsg{Code: '?', Text: "?"})
			m = next.(model)
			view := m.View().Content
			assertAnchoredBottom(view)
			_, helpY := findLastRenderedCoords(t, view, "quit and stop daemon")
			x, barY := findLastRenderedCoords(t, view, "Hashes")
			assert.Less(t, helpY, barY)
			assert.Equal(t, tc.height-1, barY)

			next, _ = m.Update(tea.MouseClickMsg{X: x, Y: barY, Button: tea.MouseLeft})
			m = next.(model)
			assert.True(t, m.showHashes)

			// Showing the exit confirmation hint keeps the button bar at the bottom.
			next, _ = m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
			m = next.(model)
			view = m.View().Content
			assertAnchoredBottom(view)
			_, hintY := findLastRenderedCoords(t, view, "Press ctrl+c again to quit")
			assert.Less(t, hintY, tc.height-1)
		})
	}

	t.Run("overlay keeps exit hint within terminal height", func(t *testing.T) {
		branch, verification := sampleStatusData()
		m := NewModelWithRepo(branch, verification, daemon.State{Running: true}, ui.New(true, true), "/tmp/repo", defaultRefreshInterval)
		sized, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
		m = sized.(model)

		next, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		m = next.(model)
		require.True(t, m.showDetail)

		next, _ = m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
		m = next.(model)
		lines := strings.Split(stripANSI(m.View().Content), "\n")
		require.Len(t, lines, 30)
		assert.Contains(t, lines[29], "Press ctrl+c again to quit")
	})
}

func TestHashPushToTalkAndButtonToggleCoexist(t *testing.T) {
	branch, verification := sampleStatusData()
	branch.Snapshot.Stacks = []commitstack.Stack{
		{Tip: branch.Outcomes[0].Hash, ChangeID: "I0123456789"},
	}
	m := NewModelWithRepo(branch, verification, daemon.State{Running: true}, ui.New(false, true), "/tmp/repo", defaultRefreshInterval)
	sized, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	enhanced, _ := sized.Update(tea.KeyboardEnhancementsMsg{Flags: 0b1011})
	m = enhanced.(model)

	// Holding h shows hashes while held and restores IDs on uppercase/basecode release.
	next, _ := m.Update(tea.KeyPressMsg{Code: 'h', Text: "h"})
	m = next.(model)
	assert.True(t, m.showHashes)
	next, _ = m.Update(tea.KeyPressMsg{Code: 'h', Text: "h", IsRepeat: true})
	m = next.(model)
	assert.True(t, m.showHashes)
	next, _ = m.Update(tea.KeyReleaseMsg{Code: 'H'})
	m = next.(model)
	assert.False(t, m.showHashes)

	// If a key release is ever missed, pressing h again recovers back to ID.
	next, _ = m.Update(tea.KeyPressMsg{Code: 'h', Text: "h"})
	m = next.(model)
	assert.True(t, m.showHashes)
	next, _ = m.Update(tea.KeyPressMsg{Code: 'h', Text: "h"})
	m = next.(model)
	assert.False(t, m.showHashes)

	// Toggling the Hashes button persists across BlurMsg and toggles off on second click.
	x, y := findLastRenderedCoords(t, m.View().Content, "Hashes")
	next, _ = m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	m = next.(model)
	assert.True(t, m.showHashes)
	next, _ = m.Update(tea.BlurMsg{})
	m = next.(model)
	assert.True(t, m.showHashes)

	// Holding h while button-toggled peeks back at IDs and returns to Hash on release.
	next, _ = m.Update(tea.KeyPressMsg{Code: 'h', Text: "h"})
	m = next.(model)
	assert.False(t, m.showHashes)
	next, _ = m.Update(tea.KeyReleaseMsg{Code: 'р', BaseCode: 'h'})
	m = next.(model)
	assert.True(t, m.showHashes)

	// Clicking Hashes again toggles back to ID.
	next, _ = m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	m = next.(model)
	assert.False(t, m.showHashes)
}

func TestDetailButtonsTabNavigationAndHelpBehindQuestionMark(t *testing.T) {
	branch, verification := sampleStatusData()
	m := NewModelWithRepo(branch, verification, daemon.State{Running: true}, ui.New(false, true), "/tmp/repo", defaultRefreshInterval)
	sized, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 26})
	m = sized.(model)

	opened, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = opened.(model)
	require.True(t, m.showDetail)

	initial := stripANSI(m.View().Content)
	assert.Contains(t, initial, "[Retry] [Skip] | [Close]")
	assert.NotContains(t, initial, "[?]")
	assert.NotContains(t, initial, "gg")
	assert.NotContains(t, initial, "scroll up")

	// Tab into buttons and move across the separator to Close.
	next, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	m = next.(model)
	assert.Contains(t, m.View().Content, ">[Retry]<")

	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	next, _ = next.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	m = next.(model)
	assert.Contains(t, m.View().Content, ">[Close]<")

	// '?' key toggles key maps while keeping the overlay within terminal height.
	next, _ = m.Update(tea.KeyPressMsg{Code: '?', Text: "?"})
	m = next.(model)
	expanded := stripANSI(m.View().Content)
	assert.Contains(t, expanded, "scroll up")
	assert.Contains(t, expanded, "tab/shift+tab")
	assert.LessOrEqual(t, lipgloss.Height(expanded), 26)

	// Esc blurs buttons back to the viewport without closing the pop-over.
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m = next.(model)
	assert.True(t, m.showDetail)
	assert.NotContains(t, m.View().Content, ">[")

	// Shift+Tab focuses Close; Enter activates it and closes the pop-over.
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	m = next.(model)
	assert.Contains(t, m.View().Content, ">[Close]<")
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = next.(model)
	assert.False(t, m.showDetail)
}

func TestDetailButtonsClickAndTapInFullAndCompactLayouts(t *testing.T) {
	for _, tc := range []struct {
		name         string
		colorEnabled bool
		width        int
		height       int
	}{
		{name: "full color", colorEnabled: true, width: 100, height: 26},
		{name: "full plain", colorEnabled: false, width: 100, height: 26},
		{name: "compact color", colorEnabled: true, width: 42, height: 34},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, branch := setupFailedRepo(t)
			verification := verifier.BranchResult{Snapshot: branch.Snapshot}
			m := NewModelWithRepo(branch, verification, daemon.State{Running: true}, ui.New(tc.colorEnabled, true), dir, defaultRefreshInterval)
			sized, _ := m.Update(tea.WindowSizeMsg{Width: tc.width, Height: tc.height})
			m = sized.(model)

			// Select the failed commit (cursor 2) and open detail.
			next, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
			next, _ = next.Update(tea.KeyPressMsg{Code: tea.KeyDown})
			next, _ = next.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			m = next.(model)
			require.True(t, m.showDetail)

			// Press '?' to reveal key map info while keeping button hit coords accurate.
			next, _ = m.Update(tea.KeyPressMsg{Code: '?', Text: "?"})
			m = next.(model)
			expanded := stripANSI(m.View().Content)
			assert.Contains(t, expanded, "scroll up")
			assert.LessOrEqual(t, lipgloss.Height(expanded), tc.height)

			// Hover and click 'Close' at its rendered screen coordinates.
			x, y := findLastRenderedCoords(t, m.View().Content, "Close")
			next, _ = m.Update(tea.MouseMotionMsg{X: x, Y: y})
			m = next.(model)
			assert.Equal(t, btnClose, m.detailButtons.HoveredID())

			next, _ = m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
			m = next.(model)
			assert.False(t, m.showDetail)

			// Reopen detail and click 'Retry' to reset validation.
			next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			m = next.(model)
			require.True(t, m.showDetail)
			x, y = findLastRenderedCoords(t, m.View().Content, "Retry")
			next, cmd := m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
			require.NotNil(t, cmd)
			next, _ = next.Update(cmd())
			m = next.(model)
			assert.False(t, m.showDetail)
			assert.Equal(t, validator.StatePending{}, m.branch.Outcomes[2].State)
		})
	}
}

func TestSelectionFollowsRunningChangeAtStartup(t *testing.T) {
	branch, verification := sampleStatusData()
	branch.Outcomes[1].State = validator.StateRunning{}
	m := NewModelWithRepo(branch, verification, daemon.State{Running: true}, ui.New(false, true), "/tmp/repo", 250*time.Millisecond)
	require.Equal(t, 0, m.table.Cursor())

	next, _ := m.Update(refreshMsg{gen: m.refreshGen, branch: branch, verification: verification, daemon: daemon.State{Running: true}})
	m = next.(model)
	assert.Equal(t, 1, m.table.Cursor())

	view := stripANSI(m.View().Content)
	for line := range strings.SplitSeq(view, "\n") {
		if strings.Contains(line, "Second commit") {
			assert.Contains(t, line, "▸")
		}
		if strings.Contains(line, "First commit") {
			assert.NotContains(t, line, "▸")
		}
	}
}

func TestSelectionFollowsRunningChangeAsItAdvances(t *testing.T) {
	branch, verification := sampleStatusData()
	branch.Outcomes[0].State = validator.StatePassed{}
	branch.Outcomes[1].State = validator.StateRunning{}
	m := NewModelWithRepo(branch, verification, daemon.State{Running: true}, ui.New(false, true), "/tmp/repo", 250*time.Millisecond)

	next, _ := m.Update(refreshMsg{gen: m.refreshGen, branch: branch, verification: verification, daemon: daemon.State{Running: true}})
	m = next.(model)
	require.Equal(t, 1, m.table.Cursor())

	// A later running outcome moves the selection again.
	branch.Outcomes[1].State = validator.StatePassed{}
	branch.Outcomes = append(branch.Outcomes, validator.BranchOutcome{Hash: "ccccccc3333333", Subject: "Third commit", State: validator.StateRunning{}})
	next, _ = m.Update(refreshMsg{gen: m.refreshGen, branch: branch, verification: verification, daemon: daemon.State{Running: true}})
	m = next.(model)
	assert.Equal(t, 2, m.table.Cursor())

	// With no running outcome the selection stays where it is.
	branch.Outcomes[2].State = validator.StatePassed{}
	next, _ = m.Update(refreshMsg{gen: m.refreshGen, branch: branch, verification: verification, daemon: daemon.State{Running: true}})
	m = next.(model)
	assert.Equal(t, 2, m.table.Cursor())
}

func TestSelectionFollowShowsRunningChangeWithUnvalidatedChanges(t *testing.T) {
	branch, verification := statusBranchWithSubjects(
		"Change 00", "Change 01", "Change 02", "Change 03", "Change 04",
		"Change 05", "Change 06", "Change 07", "Change 08", "Change 09",
	)
	for i := range 3 {
		branch.Outcomes[i].State = validator.StatePassed{}
	}
	branch.Outcomes[3].State = validator.StateRunning{}
	daemonState := daemon.State{Running: true}
	m := NewModelWithRepo(branch, verification, daemonState, ui.New(false, true), "/tmp/repo", 250*time.Millisecond)
	sized, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 12})
	m = sized.(model)
	height := m.table.Height()
	require.Positive(t, height)
	require.Less(t, height, len(branch.Outcomes)-3, "test needs more unvalidated changes than fit")

	next, _ := m.Update(refreshMsg{gen: m.refreshGen, branch: branch, verification: verification, daemon: daemonState})
	m = next.(model)
	rows := visibleSubjectLines(stripANSI(m.View().Content), "Change ")
	require.Len(t, rows, height)
	assert.Contains(t, rows[0], "Change 03")
	assert.Contains(t, rows[0], "▸")
	assert.Contains(t, rows[1], "Change 04")
	assert.Contains(t, rows[height-1], fmt.Sprintf("Change %02d", 3+height-1))
}

func TestSelectionFollowShowsLastChangeWhenRunningNearEnd(t *testing.T) {
	branch, verification := statusBranchWithSubjects(
		"Change 00", "Change 01", "Change 02", "Change 03", "Change 04",
		"Change 05", "Change 06", "Change 07", "Change 08", "Change 09",
	)
	for i := range 8 {
		branch.Outcomes[i].State = validator.StatePassed{}
	}
	branch.Outcomes[8].State = validator.StateRunning{}
	daemonState := daemon.State{Running: true}
	m := NewModelWithRepo(branch, verification, daemonState, ui.New(false, true), "/tmp/repo", 250*time.Millisecond)
	sized, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 12})
	m = sized.(model)
	require.GreaterOrEqual(t, m.table.Height(), 2)

	next, _ := m.Update(refreshMsg{gen: m.refreshGen, branch: branch, verification: verification, daemon: daemonState})
	m = next.(model)
	rows := visibleSubjectLines(stripANSI(m.View().Content), "Change ")
	require.NotEmpty(t, rows)
	assert.Contains(t, rows[len(rows)-1], "Change 09")
	selected := slices.IndexFunc(rows, func(row string) bool { return strings.Contains(row, "▸") })
	require.NotEqual(t, -1, selected)
	assert.Contains(t, rows[selected], "Change 08")
}

func statusBranchWithSubjects(subjects ...string) (validator.BranchResult, verifier.BranchResult) {
	outcomes := make([]validator.BranchOutcome, len(subjects))
	for i, subject := range subjects {
		outcomes[i] = validator.BranchOutcome{
			Hash:    fmt.Sprintf("%014x", i+1),
			Subject: subject,
			State:   validator.StatePending{},
		}
	}
	branch := validator.BranchResult{
		Snapshot: commitstack.Snapshot{
			Branch: "feature",
			Head:   outcomes[len(outcomes)-1].Hash,
			Base:   outcomes[0].Hash,
		},
		Outcomes: outcomes,
	}
	return branch, verifier.BranchResult{Snapshot: branch.Snapshot}
}

func visibleSubjectLines(view, prefix string) []string {
	rows := make([]string, 0)
	for line := range strings.SplitSeq(view, "\n") {
		if strings.Contains(line, prefix) {
			rows = append(rows, line)
		}
	}
	return rows
}

func TestSelectionFollowsFailureWhenPausedOnFailure(t *testing.T) {
	subjects := []string{"Base", "First", "Second", "Third", "Fourth", "Fifth", "Sixth", "Seventh"}
	hashes := []string{
		"aaaaaaa1111111", "bbbbbbb2222222", "ccccccc3333333", "ddddddd4444444",
		"eeeeeee5555555", "fffffff6666666", "00000007777777", "11111118888888",
	}
	outcomes := make([]validator.BranchOutcome, len(subjects))
	for i, subject := range subjects {
		state := validator.State(validator.StatePending{})
		switch i {
		case 0:
			state = validator.StatePassed{}
		case 5:
			state = validator.StateFailed{}
		}
		outcomes[i] = validator.BranchOutcome{Hash: hashes[i], Subject: subject, State: state}
	}
	branch := validator.BranchResult{
		Snapshot: commitstack.Snapshot{Branch: "feature", Head: hashes[7], Base: hashes[0]},
		Outcomes: outcomes,
	}
	verification := verifier.BranchResult{Snapshot: branch.Snapshot}
	daemonState := daemon.State{Running: true, PausedOnFailure: true}
	m := NewModelWithRepo(branch, verification, daemonState, ui.New(false, true), "/tmp/repo", 250*time.Millisecond)
	sized, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 12})
	m = sized.(model)
	require.NotContains(t, stripANSI(m.View().Content), "Fifth")

	next, _ := m.Update(refreshMsg{gen: m.refreshGen, branch: branch, verification: verification, daemon: daemonState})
	m = next.(model)
	require.Equal(t, 5, m.table.Cursor())
	view := stripANSI(m.View().Content)
	assert.Contains(t, view, "Fifth")
	for line := range strings.SplitSeq(view, "\n") {
		if strings.Contains(line, "Fifth") {
			assert.Contains(t, line, "▸")
		}
	}
}

func TestMouseWheelScrollsChangesList(t *testing.T) {
	branch, verification := statusBranchWithSubjects(
		"Change 00", "Change 01", "Change 02", "Change 03", "Change 04",
		"Change 05", "Change 06", "Change 07", "Change 08", "Change 09",
	)
	m := NewModelWithRepo(branch, verification, daemon.State{}, ui.New(false, true), "/tmp/repo", defaultRefreshInterval)
	sized, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 12})
	m = sized.(model)
	require.Equal(t, 0, m.table.Cursor())

	next, _ := m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelDown})
	m = next.(model)
	assert.Equal(t, 3, m.table.Cursor())

	next, _ = m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	m = next.(model)
	assert.Equal(t, 0, m.table.Cursor())

	next, _ = m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelLeft})
	m = next.(model)
	assert.Equal(t, 0, m.table.Cursor())
}

func TestSelectionManualMoveHoldsFollowing(t *testing.T) {
	branch, verification := sampleStatusData()
	branch.Outcomes[0].State = validator.StateRunning{}
	branch.Outcomes[1].State = validator.StatePassed{}
	m := NewModelWithRepo(branch, verification, daemon.State{Running: true}, ui.New(false, true), "/tmp/repo", 250*time.Millisecond)

	next, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m = next.(model)
	require.Equal(t, 1, m.table.Cursor())

	// The refresh does not take the selection back to the running change.
	next, _ = m.Update(refreshMsg{gen: m.refreshGen, branch: branch, verification: verification, daemon: daemon.State{Running: true}})
	m = next.(model)
	assert.Equal(t, 1, m.table.Cursor())

	// Once the wait has elapsed, the next refresh follows again.
	m.selectionTouchedAt = time.Now().Add(-followDelay) // simulate an elapsed wait without sleeping
	next, _ = m.Update(refreshMsg{gen: m.refreshGen, branch: branch, verification: verification, daemon: daemon.State{Running: true}})
	m = next.(model)
	assert.Equal(t, 0, m.table.Cursor())
}

func TestSelectionFollowHoldsWhilePopOverOpen(t *testing.T) {
	cases := []struct {
		name        string
		daemon      daemon.State
		open, close tea.KeyPressMsg
		shown       func(model) bool
	}{
		{
			name:   "feedback",
			daemon: daemon.State{Running: true},
			open:   tea.KeyPressMsg{Code: tea.KeyEnter},
			close:  tea.KeyPressMsg{Code: tea.KeyEscape},
			shown:  func(m model) bool { return m.showDetail },
		},
		{
			name:   "processes",
			daemon: daemon.State{Running: true, PID: 4242},
			open:   tea.KeyPressMsg{Code: 'P', Text: "P"},
			close:  tea.KeyPressMsg{Code: tea.KeyEscape},
			shown:  func(m model) bool { return m.showProcesses },
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			branch, verification := sampleStatusData()
			branch.Outcomes[0].State = validator.StatePassed{}
			branch.Outcomes[1].State = validator.StateRunning{}
			m := NewModelWithRepo(branch, verification, tc.daemon, ui.New(false, true), "/tmp/repo", 250*time.Millisecond)
			refresh := func() {
				next, _ := m.Update(refreshMsg{gen: m.refreshGen, branch: branch, verification: verification, daemon: tc.daemon})
				m = next.(model)
			}

			next, _ := m.Update(tc.open)
			m = next.(model)
			require.True(t, tc.shown(m))

			// An open pop-over keeps the selection even after the wait elapses.
			m.selectionTouchedAt = time.Now().Add(-followDelay) // simulate an elapsed wait without sleeping
			refresh()
			assert.Equal(t, 0, m.table.Cursor())

			// Closing restarts the wait, so the next refresh still does not move.
			next, _ = m.Update(tc.close)
			m = next.(model)
			require.False(t, tc.shown(m))
			refresh()
			assert.Equal(t, 0, m.table.Cursor())

			// After the wait elapses, the next refresh follows the running change.
			m.selectionTouchedAt = time.Now().Add(-followDelay) // simulate an elapsed wait without sleeping
			refresh()
			assert.Equal(t, 1, m.table.Cursor())
		})
	}
}
