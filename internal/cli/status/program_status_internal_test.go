package status

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/tillit/internal/daemon"
	"github.com/nnutter/tillit/internal/ui"
	"github.com/nnutter/tillit/internal/validator"
	"github.com/nnutter/tillit/internal/verifier"
)

func TestViewProgramStatus(t *testing.T) {
	type testCase struct {
		name            string
		states          []string
		wantState       tea.ProgramState
		wantHasProgress bool
		wantProgress    int
		wantQuitState   tea.ProgramState
	}

	cases := []testCase{
		{
			name:          "empty branch is idle",
			wantState:     tea.ProgramStateIdle,
			wantQuitState: tea.ProgramStateIdle,
		},
		{
			name:            "running starts at 0 percent",
			states:          []string{"running", "pending"},
			wantState:       tea.ProgramStateWorking,
			wantHasProgress: true,
			wantProgress:    0,
			wantQuitState:   tea.ProgramStateIdle,
		},
		{
			name:            "running reports passed and failed over total",
			states:          []string{"passed", "failed", "running", "pending"},
			wantState:       tea.ProgramStateWorking,
			wantHasProgress: true,
			wantProgress:    50,
			wantQuitState:   tea.ProgramStateIdle,
		},
		{
			name:            "running counts error as completed",
			states:          []string{"passed", "error", "running"},
			wantState:       tea.ProgramStateWorking,
			wantHasProgress: true,
			wantProgress:    66,
			wantQuitState:   tea.ProgramStateIdle,
		},
		{
			name:          "any failed without running is error",
			states:        []string{"passed", "failed", "pending"},
			wantState:     tea.ProgramStateError,
			wantQuitState: tea.ProgramStateError,
		},
		{
			name:          "any error without running is error",
			states:        []string{"passed", "error", "pending"},
			wantState:     tea.ProgramStateError,
			wantQuitState: tea.ProgramStateError,
		},
		{
			name:          "pending without running or failed is blocked",
			states:        []string{"passed", "pending"},
			wantState:     tea.ProgramStateBlocked,
			wantQuitState: tea.ProgramStateIdle,
		},
		{
			name:          "all passed is done",
			states:        []string{"passed", "passed"},
			wantState:     tea.ProgramStateDone,
			wantQuitState: tea.ProgramStateDone,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			outcomes := make([]validator.BranchOutcome, len(tc.states))
			for i, raw := range tc.states {
				state, err := validator.ParseState(raw)
				require.NoError(t, err)
				outcomes[i] = validator.BranchOutcome{State: state}
			}
			m := NewModel(
				validator.BranchResult{Outcomes: outcomes},
				verifier.BranchResult{},
				daemon.State{Running: true},
				ui.New(false, true),
			)

			ps := m.View().ProgramStatus
			require.NotNil(t, ps)
			assert.Equal(t, tc.wantState, ps.State)
			assert.Equal(t, "tillit", ps.App)
			assert.Equal(t, tc.wantHasProgress, ps.HasProgress)
			assert.Equal(t, tc.wantProgress, ps.Progress)

			next, _ := m.Update(tea.KeyPressMsg{Code: 'q', Text: "q"})
			quitPS := next.(model).View().ProgramStatus
			require.NotNil(t, quitPS)
			assert.Equal(t, tc.wantQuitState, quitPS.State)
			assert.Equal(t, "tillit", quitPS.App)
		})
	}
}
