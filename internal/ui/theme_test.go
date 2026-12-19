package ui_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/nnutter/tillit/internal/ui"
)

func TestSemanticSymbolsAndSharedStateColors(t *testing.T) {
	theme := ui.New(true, true)
	assert.Equal(t, "▲", theme.SymError)
	assert.Equal(t, "▶", theme.SymRunning)
	assert.Equal(t, theme.SymRunning, theme.SymRunningValidation)
	assert.Equal(t, theme.ValidationFailed.Render("x"), theme.ValidationError.Render("x"))
	assert.Equal(t, theme.VerificationRejected.Render("x"), theme.VerificationError.Render("x"))
	assert.Equal(t, theme.ValidationRunning.Render("x"), theme.DaemonRunning.Render("x"))
}
