package xdesignet_test

import (
	"regexp"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/tillit/internal/xdesignet"
)

var ansiPattern = regexp.MustCompile(`\x1b\[[0-9;]*[a-zA-Z]`)

func stripANSI(s string) string {
	return ansiPattern.ReplaceAllString(s, "")
}

func TestButtonBarFocusCyclingAndItemUpdates(t *testing.T) {
	bar := xdesignet.NewButtonBar(
		xdesignet.DefaultButtonStyles(false, true),
		xdesignet.Button("retry", "Retry"),
		xdesignet.Button("skip", "Skip"),
		xdesignet.Button("close", "Close"),
	)

	assert.False(t, bar.Focused())
	assert.Empty(t, bar.FocusedID())

	// Forward cycling traverses unfocused -> items -> unfocused.
	assert.True(t, bar.FocusNext())
	assert.Equal(t, "retry", bar.FocusedID())
	assert.Contains(t, bar.Render(80), ">[Retry]<")

	assert.True(t, bar.FocusNext())
	assert.Equal(t, "skip", bar.FocusedID())
	bar.MoveRight()
	assert.Equal(t, "close", bar.FocusedID())
	bar.MoveRight()
	assert.Equal(t, "retry", bar.FocusedID())
	bar.MoveLeft()
	assert.Equal(t, "close", bar.FocusedID())

	// Updating items preserves focus on the same button ID even if its index moves.
	bar.SetItems(
		xdesignet.Button("close", "Close"),
		xdesignet.Button("retry", "Retry"),
	)
	assert.Equal(t, "close", bar.FocusedID())

	// Removing the focused button clears focus cleanly.
	bar.SetItems(xdesignet.Button("retry", "Retry"))
	assert.False(t, bar.Focused())

	// Backward cycling traverses unfocused -> last -> first -> unfocused.
	bar.SetItems(
		xdesignet.Button("retry", "Retry"),
		xdesignet.Button("close", "Close"),
	)
	assert.True(t, bar.FocusPrev())
	assert.Equal(t, "close", bar.FocusedID())
	assert.True(t, bar.FocusPrev())
	assert.Equal(t, "retry", bar.FocusedID())
	assert.False(t, bar.FocusPrev())
	assert.False(t, bar.Focused())
}

func TestButtonBarWrappingAndCompositorHitTesting(t *testing.T) {
	for _, colorEnabled := range []bool{false, true} {
		name := "plain"
		if colorEnabled {
			name = "color"
		}
		t.Run(name, func(t *testing.T) {
			bar := xdesignet.NewButtonBar(
				xdesignet.DefaultButtonStyles(colorEnabled, true),
				xdesignet.Button("feedback", "Feedback"),
				xdesignet.Button("retry", "Retry"),
				xdesignet.Button("skip", "Skip"),
				xdesignet.Button("close", "Close"),
			)

			const (
				maxWidth = 20
				originX  = 4
				originY  = 3
			)
			rendered, comp := bar.Layout(maxWidth, originX, originY)
			require.NotNil(t, comp)

			lines := strings.Split(stripANSI(rendered), "\n")
			require.Greater(t, len(lines), 1, "narrow maxWidth should wrap buttons across multiple rows")
			for _, line := range lines {
				assert.LessOrEqual(t, lipgloss.Width(line), maxWidth)
			}

			// Verify every button label's rendered screen cell hits its own ID.
			for _, tc := range []struct {
				id    string
				label string
			}{
				{id: "feedback", label: "Feedback"},
				{id: "retry", label: "Retry"},
				{id: "skip", label: "Skip"},
				{id: "close", label: "Close"},
			} {
				var found bool
				for rowIdx, line := range lines {
					col := strings.Index(line, tc.label)
					if col < 0 {
						continue
					}
					found = true
					x := originX + lipgloss.Width(line[:col])
					y := originY + rowIdx
					assert.Equal(t, tc.id, xdesignet.HitButtonID(comp, x, y))
					assert.Equal(t, tc.id, xdesignet.HitButtonID(comp, x+len(tc.label)-1, y))
				}
				require.True(t, found, "expected %q in rendered output %q", tc.label, rendered)
			}

			// Outside the bar misses.
			assert.Empty(t, xdesignet.HitButtonID(comp, originX-1, originY))
			assert.Empty(t, xdesignet.HitButtonID(comp, originX, originY-1))
		})
	}
}

func TestButtonBarHoverAndUnderlineRendering(t *testing.T) {
	styles := xdesignet.DefaultButtonStyles(true, true)
	bar := xdesignet.NewButtonBar(
		styles,
		xdesignet.ButtonItem{ID: "retry", Label: "Retry", UnderlineIndex: 0},
		xdesignet.Button("skip", "Skip"),
	)

	blurred := bar.Render(80)
	assert.True(t, bar.SetHoveredID("skip"))
	assert.False(t, bar.SetHoveredID("skip"))
	hovered := bar.Render(80)
	assert.NotEqual(t, blurred, hovered, "hovering a button should visually change its rendering")

	assert.True(t, bar.SetHoveredID(""))
	assert.Equal(t, blurred, bar.Render(80))
}

func TestButtonBarSeparatorsSkipFocusAndDropOnWrap(t *testing.T) {
	bar := xdesignet.NewButtonBar(
		xdesignet.DefaultButtonStyles(false, true),
		xdesignet.Button("feedback", "Feedback"),
		xdesignet.Button("retry", "Retry"),
		xdesignet.ButtonSeparator(),
		xdesignet.Button("view", "View"),
	)

	// Single row renders separator and keeps accurate hit coords after it.
	single, comp := bar.Layout(80, 0, 0)
	assert.Equal(t, "[Feedback] [Retry] | [View]", single)
	sepCol := strings.Index(single, "|")
	viewCol := strings.Index(single, "[View]")
	assert.Empty(t, xdesignet.HitButtonID(comp, sepCol, 0))
	assert.Equal(t, "view", xdesignet.HitButtonID(comp, viewCol, 0))

	// Narrow width wraps the second group cleanly without a dangling separator.
	wrapped, wcomp := bar.Layout(20, 0, 0)
	lines := strings.Split(wrapped, "\n")
	require.Len(t, lines, 2)
	assert.Equal(t, "[Feedback] [Retry]", lines[0])
	assert.Equal(t, "[View]", lines[1])
	assert.Equal(t, "view", xdesignet.HitButtonID(wcomp, 0, 1))

	// Focus cycling skips the separator in both directions.
	assert.True(t, bar.FocusNext())
	assert.Equal(t, "feedback", bar.FocusedID())
	assert.True(t, bar.FocusNext())
	assert.Equal(t, "retry", bar.FocusedID())
	assert.True(t, bar.FocusNext())
	assert.Equal(t, "view", bar.FocusedID())
	assert.False(t, bar.FocusNext())

	assert.True(t, bar.FocusPrev())
	assert.Equal(t, "view", bar.FocusedID())
	assert.True(t, bar.FocusPrev())
	assert.Equal(t, "retry", bar.FocusedID())
}

func TestButtonBarLayoutAlignedCentersEachRow(t *testing.T) {
	bar := xdesignet.NewButtonBar(
		xdesignet.DefaultButtonStyles(false, true),
		xdesignet.Button("retry", "Retry"),
		xdesignet.Button("close", "Close"),
	)

	const containerWidth = 30
	rendered, comp := bar.LayoutAligned(10, 2, func(lineWidth int) int {
		return (containerWidth - lineWidth) / 2
	})
	require.NotNil(t, comp)

	lines := strings.Split(rendered, "\n")
	require.Len(t, lines, 2)
	row0X := (containerWidth - lipgloss.Width(lines[0])) / 2
	row1X := (containerWidth - lipgloss.Width(lines[1])) / 2
	assert.Equal(t, "retry", xdesignet.HitButtonID(comp, row0X, 2))
	assert.Equal(t, "close", xdesignet.HitButtonID(comp, row1X, 3))
	assert.Empty(t, xdesignet.HitButtonID(comp, 0, 2))
}
