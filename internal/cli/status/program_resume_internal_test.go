package status

import (
	"path/filepath"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/tillit/internal/daemon"
	"github.com/nnutter/tillit/internal/ui"
	"github.com/nnutter/tillit/internal/validator"
	"github.com/nnutter/tillit/internal/verifier"
)

func TestBuildProgramResume(t *testing.T) {
	type testCase struct {
		name        string
		interactive bool
		interval    time.Duration
		noStart     bool
		eager       bool
		wantArgs    []string
	}

	dir := t.TempDir()
	cases := []testCase{
		{
			name:     "defaults omit optional flags",
			interval: defaultRefreshInterval,
			wantArgs: []string{"tillit"},
		},
		{
			name:        "preserves explicit flags",
			interactive: true,
			interval:    time.Second,
			noStart:     true,
			eager:       true,
			wantArgs:    []string{"tillit", "--interactive", "--interval", "1s", "--no-start", "--eager"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := buildProgramResume(dir, tc.interactive, tc.interval, tc.noStart, tc.eager)
			require.NotNil(t, got)
			assert.Equal(t, tc.wantArgs, got.Args)
			assert.Equal(t, dir, got.Dir)
			assert.True(t, filepath.IsAbs(got.Dir))
		})
	}
}

func TestViewProgramResumeClearsOnQuit(t *testing.T) {
	type testCase struct {
		name    string
		key     tea.KeyPressMsg
		presses int
	}

	cases := []testCase{
		{name: "quit", key: tea.KeyPressMsg{Code: 'q', Text: "q"}, presses: 1},
		{name: "quit and stop", key: tea.KeyPressMsg{Code: 'Q', Text: "Q"}, presses: 1},
		{name: "ctrl+c twice", key: tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}, presses: 2},
	}

	dir := t.TempDir()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := NewModel(
				validator.BranchResult{},
				verifier.BranchResult{},
				daemon.State{Running: true},
				ui.New(false, true),
			)
			m.resume = buildProgramResume(dir, false, defaultRefreshInterval, false, false)

			pr := m.View().ProgramResume
			require.NotNil(t, pr)
			assert.Equal(t, []string{"tillit"}, pr.Args)
			assert.Equal(t, dir, pr.Dir)

			var next tea.Model = m
			for range tc.presses {
				next, _ = next.Update(tc.key)
			}
			assert.Nil(t, next.(model).View().ProgramResume)
		})
	}
}
