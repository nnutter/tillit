package xdesignet

import (
	"slices"
	"strings"

	"charm.land/lipgloss/v2"
)

const (
	// NoUnderline disables mnemonic underlining on a ButtonItem or ButtonOpts.
	NoUnderline = -1

	defaultButtonPadding = 1
	defaultButtonSpacing = 1
)

// DefaultButtonStyles returns semantic button styles adapted to light or dark
// terminal backgrounds.
func DefaultButtonStyles(colorEnabled, hasDark bool) ButtonStyles {
	if !colorEnabled {
		return ButtonStyles{}
	}
	ld := lipgloss.LightDark(hasDark)
	onPrimary := ld(lipgloss.Color("#FFFFFF"), lipgloss.Color("#0F0F0F"))
	fgBase := ld(lipgloss.Color("#1F2937"), lipgloss.Color("#E4E4E7"))
	fgHovered := ld(lipgloss.Color("#111827"), lipgloss.Color("#FAFAFA"))
	fgMuted := ld(lipgloss.Color("#6B7280"), lipgloss.Color("#9CA3AF"))
	bgFocused := ld(lipgloss.Color("#6D28D9"), lipgloss.Color("#A78BFA"))
	bgBlurred := ld(lipgloss.Color("#E5E7EB"), lipgloss.Color("#27272A"))
	bgHovered := ld(lipgloss.Color("#D1D5DB"), lipgloss.Color("#3F3F46"))
	bgInactive := ld(lipgloss.Color("#F3F4F6"), lipgloss.Color("#18181B"))
	return ButtonStyles{
		ColorEnabled: true,
		Focused:      lipgloss.NewStyle().Foreground(onPrimary).Background(bgFocused).Bold(true),
		Blurred:      lipgloss.NewStyle().Foreground(fgBase).Background(bgBlurred),
		Hovered:      lipgloss.NewStyle().Foreground(fgHovered).Background(bgHovered),
		Inactive:     lipgloss.NewStyle().Foreground(fgBase).Background(bgInactive),
		Separator:    lipgloss.NewStyle().Foreground(fgMuted),
	}
}

// ButtonStyles configures the visual appearance of a button in each state.
// Modeled after Charm's Crush button styles with light/dark surface states
// and a plain-text fallback when ColorEnabled is false.
type ButtonStyles struct {
	ColorEnabled bool
	Focused      lipgloss.Style
	Blurred      lipgloss.Style
	Hovered      lipgloss.Style
	Inactive     lipgloss.Style
	Separator    lipgloss.Style
}

// ButtonOpts defines rendering options for a single button.
type ButtonOpts struct {
	Text           string
	UnderlineIndex int
	Selected       bool
	Hovered        bool
	Inactive       bool
	Padding        int
}

// RenderButton renders a single button in the style corresponding to its state.
// When ColorEnabled is false, buttons render as plain bracketed labels so focus
// remains legible without ANSI styling.
func RenderButton(styles ButtonStyles, opts ButtonOpts) string {
	if !styles.ColorEnabled {
		return renderPlainButton(opts)
	}
	style := selectButtonStyle(styles, opts)
	pad := opts.Padding
	if pad <= 0 {
		pad = defaultButtonPadding
	}
	rendered := style.Padding(0, pad).Render(opts.Text)
	if isValidUnderlineIndex(opts.UnderlineIndex, len(opts.Text)) {
		start := pad + opts.UnderlineIndex
		rendered = lipgloss.StyleRanges(rendered, lipgloss.NewRange(start, start+1, style.Underline(true)))
	}
	return rendered
}

func renderPlainButton(opts ButtonOpts) string {
	if opts.Selected {
		return ">[" + opts.Text + "]<"
	}
	return "[" + opts.Text + "]"
}

func selectButtonStyle(styles ButtonStyles, opts ButtonOpts) lipgloss.Style {
	if opts.Selected {
		if opts.Hovered {
			return styles.Focused.Bold(true)
		}
		return styles.Focused
	}
	if opts.Hovered {
		return styles.Hovered.Bold(true)
	}
	if opts.Inactive {
		return styles.Inactive
	}
	return styles.Blurred
}

func isValidUnderlineIndex(index, length int) bool {
	if index < 0 {
		return false
	}
	return index < length
}

// Button creates a ButtonItem with no underlined mnemonic character.
func Button(id, label string) ButtonItem {
	return ButtonItem{
		ID:             id,
		Label:          label,
		UnderlineIndex: NoUnderline,
	}
}

// ButtonSeparator returns a non-interactive visual divider between button groups.
func ButtonSeparator() ButtonItem {
	return ButtonItem{
		Separator:      true,
		UnderlineIndex: NoUnderline,
	}
}

// ButtonItem describes one interactive button or visual separator in a ButtonBar.
type ButtonItem struct {
	ID             string
	Label          string
	UnderlineIndex int
	Separator      bool
}

// NewButtonBar creates an unfocused ButtonBar with default spacing and padding.
func NewButtonBar(styles ButtonStyles, items ...ButtonItem) ButtonBar {
	return ButtonBar{
		styles:  styles,
		items:   slices.Clone(items),
		focus:   -1,
		hovered: -1,
		padding: defaultButtonPadding,
		spacing: defaultButtonSpacing,
	}
}

// ButtonBar manages a wrapping row of interactive buttons with keyboard focus,
// mouse hover tracking, and Lip Gloss compositor hit-testing.
type ButtonBar struct {
	styles  ButtonStyles
	items   []ButtonItem
	focus   int
	hovered int
	padding int
	spacing int
}

// Blur clears keyboard focus from the button bar.
func (b *ButtonBar) Blur() {
	b.focus = -1
}

// FocusNext advances keyboard focus from unfocused -> first -> ... -> last -> unfocused.
// Separators are skipped. It reports whether a button is focused after the step.
func (b *ButtonBar) FocusNext() bool {
	if !b.isInteractive(b.focus) {
		b.focus = b.nextInteractive(-1)
		return b.Focused()
	}
	b.focus = b.nextInteractive(b.focus)
	return b.Focused()
}

// FocusPrev moves keyboard focus backward from unfocused -> last -> ... -> first -> unfocused.
// Separators are skipped. It reports whether a button is focused after the step.
func (b *ButtonBar) FocusPrev() bool {
	if !b.isInteractive(b.focus) {
		b.focus = b.prevInteractive(len(b.items))
		return b.Focused()
	}
	b.focus = b.prevInteractive(b.focus)
	return b.Focused()
}

// Focused reports whether any button in the bar currently has keyboard focus.
func (b ButtonBar) Focused() bool {
	return b.isInteractive(b.focus)
}

// FocusedID returns the ID of the currently focused button, or "" when unfocused.
func (b ButtonBar) FocusedID() string {
	if !b.isInteractive(b.focus) {
		return ""
	}
	return b.items[b.focus].ID
}

// HoveredID returns the ID of the currently hovered button, or "" when none is hovered.
func (b ButtonBar) HoveredID() string {
	if !b.isInteractive(b.hovered) {
		return ""
	}
	return b.items[b.hovered].ID
}

// Layout renders the button bar wrapped to maxWidth and returns a Lip Gloss
// Compositor whose named layers match each rendered button's screen bounds
// relative to (originX, originY).
func (b ButtonBar) Layout(maxWidth, originX, originY int) (string, *lipgloss.Compositor) {
	return b.LayoutAligned(maxWidth, originY, func(int) int {
		return originX
	})
}

// LayoutAligned renders the button bar wrapped to maxWidth and positions each
// row's hit layers using rowOriginX(rowWidth) for its left screen offset.
func (b ButtonBar) LayoutAligned(maxWidth, originY int, rowOriginX func(lineWidth int) int) (string, *lipgloss.Compositor) {
	if len(b.items) == 0 {
		return "", nil
	}
	rows := b.layoutRows(maxWidth)
	if len(rows) == 0 {
		return "", nil
	}
	lines := make([]string, len(rows))
	var layers []*lipgloss.Layer
	for rowIdx, row := range rows {
		lines[rowIdx] = row.rendered
		var ox int
		if rowOriginX != nil {
			ox = rowOriginX(row.width)
		}
		for _, cell := range row.cells {
			layers = append(layers, lipgloss.NewLayer(strings.Repeat(" ", cell.width)).
				X(ox+cell.x).
				Y(originY+rowIdx).
				ID(cell.id))
		}
	}
	return strings.Join(lines, "\n"), lipgloss.NewCompositor(layers...)
}

// MoveLeft moves keyboard focus to the previous button without leaving the bar.
func (b *ButtonBar) MoveLeft() {
	if !b.isInteractive(b.focus) {
		return
	}
	if prev := b.prevInteractive(b.focus); prev >= 0 {
		b.focus = prev
		return
	}
	b.focus = b.prevInteractive(len(b.items))
}

// MoveRight moves keyboard focus to the next button without leaving the bar.
func (b *ButtonBar) MoveRight() {
	if !b.isInteractive(b.focus) {
		return
	}
	if next := b.nextInteractive(b.focus); next >= 0 {
		b.focus = next
		return
	}
	b.focus = b.nextInteractive(-1)
}

// Render returns the button bar wrapped to maxWidth.
func (b ButtonBar) Render(maxWidth int) string {
	rendered, _ := b.Layout(maxWidth, 0, 0)
	return rendered
}

// SetHoveredID highlights the button matching id, or clears hover when id is empty
// or not found. It reports whether the hovered state changed.
func (b *ButtonBar) SetHoveredID(id string) bool {
	next := b.indexOfID(id)
	if b.hovered == next {
		return false
	}
	b.hovered = next
	return true
}

// SetItems replaces the bar's items while preserving focus and hover by ID
// whenever the referenced item remains present.
func (b *ButtonBar) SetItems(items ...ButtonItem) {
	focusedID := b.FocusedID()
	hoveredID := b.HoveredID()
	b.items = slices.Clone(items)
	b.focus = b.indexOfID(focusedID)
	b.hovered = b.indexOfID(hoveredID)
}

// SetStyles updates the visual styles used to render buttons.
func (b *ButtonBar) SetStyles(styles ButtonStyles) {
	b.styles = styles
}

func (b ButtonBar) buttonPrefix(x, gap int, gapStr, sepStr string, sepWidth int, pendingSep bool) (string, int) {
	if x <= 0 {
		return "", 0
	}
	if pendingSep {
		return gapStr + sepStr + gapStr, 2*gap + sepWidth
	}
	return gapStr, gap
}

func (b ButtonBar) effectiveSpacing() int {
	if b.spacing <= 0 {
		return defaultButtonSpacing
	}
	return b.spacing
}

func (b ButtonBar) indexOfID(id string) int {
	if id == "" {
		return -1
	}
	return slices.IndexFunc(b.items, func(item ButtonItem) bool {
		if item.Separator {
			return false
		}
		return item.ID == id
	})
}

func (b ButtonBar) isInteractive(idx int) bool {
	if idx < 0 {
		return false
	}
	if idx >= len(b.items) {
		return false
	}
	return !b.items[idx].Separator
}

func (b ButtonBar) layoutRows(maxWidth int) []buttonRow {
	gap := b.effectiveSpacing()
	gapStr := strings.Repeat(" ", gap)
	sepStr := b.renderSeparator()
	sepWidth := lipgloss.Width(sepStr)

	var (
		rows       []buttonRow
		line       strings.Builder
		cells      []buttonCell
		x          int
		pendingSep bool
	)
	for i, item := range b.items {
		if item.Separator {
			pendingSep = true
			continue
		}
		rendered := b.renderItem(i, item)
		width := lipgloss.Width(rendered)
		prefix, prefixWidth := b.buttonPrefix(x, gap, gapStr, sepStr, sepWidth, pendingSep)
		if b.shouldWrap(x, prefixWidth+width, maxWidth) {
			rows = append(rows, buttonRow{rendered: line.String(), width: x, cells: cells})
			line.Reset()
			cells = nil
			x = 0
			prefix = ""
			prefixWidth = 0
		}
		line.WriteString(prefix)
		x += prefixWidth
		line.WriteString(rendered)
		cells = append(cells, buttonCell{id: item.ID, x: x, width: width})
		x += width
		pendingSep = false
	}
	if x > 0 {
		rows = append(rows, buttonRow{rendered: line.String(), width: x, cells: cells})
	}
	return rows
}

func (b ButtonBar) nextInteractive(from int) int {
	for i := from + 1; i < len(b.items); i++ {
		if !b.items[i].Separator {
			return i
		}
	}
	return -1
}

func (b ButtonBar) prevInteractive(from int) int {
	for i := from - 1; i >= 0; i-- {
		if !b.items[i].Separator {
			return i
		}
	}
	return -1
}

func (b ButtonBar) renderItem(idx int, item ButtonItem) string {
	return RenderButton(b.styles, ButtonOpts{
		Text:           item.Label,
		UnderlineIndex: item.UnderlineIndex,
		Selected:       idx == b.focus,
		Hovered:        idx == b.hovered,
		Padding:        b.padding,
	})
}

func (b ButtonBar) renderSeparator() string {
	if !b.styles.ColorEnabled {
		return "|"
	}
	return b.styles.Separator.Render("│")
}

func (b ButtonBar) shouldWrap(x, width, maxWidth int) bool {
	if maxWidth <= 0 {
		return false
	}
	if x <= 0 {
		return false
	}
	return x+width > maxWidth
}

// HitButtonID returns the ID of the button hit at (x, y) in comp, or "" on a miss.
func HitButtonID(comp *lipgloss.Compositor, x, y int) string {
	if comp == nil {
		return ""
	}
	hit := comp.Hit(x, y)
	if hit.Empty() {
		return ""
	}
	return hit.ID()
}

type buttonCell struct {
	id    string
	x     int
	width int
}

type buttonRow struct {
	rendered string
	width    int
	cells    []buttonCell
}
