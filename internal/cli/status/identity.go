package status

import (
	"fmt"

	"github.com/nnutter/tillit/internal/ui"
)

func appendFixupBadge(label string, fixups int, theme ui.Theme) string {
	if fixups <= 0 {
		return label
	}
	return label + " " + theme.FixupBadge(fixups)
}

func tableIDWidth(id string, fixups int) int {
	if fixups <= 0 {
		return len(id)
	}
	return len(id) + len(fmt.Sprintf(" +%d", fixups))
}
