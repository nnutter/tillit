package status

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/nnutter/commitstack"

	"github.com/nnutter/tillit/internal/ui"
)

func stackIDs(stacks []commitstack.Stack) map[string]string {
	ids := make(map[string]string, len(stacks))
	for _, stack := range stacks {
		ids[stack.Tip] = shortStackID(stack)
	}
	return ids
}

func stackFixups(stacks []commitstack.Stack) map[string]int {
	fixups := make(map[string]int, len(stacks))
	for _, stack := range stacks {
		if n := len(stack.Commits) - 1; n > 0 {
			fixups[stack.Tip] = n
		}
	}
	return fixups
}

func idForTip(ids map[string]string, tip string) string {
	return cmp.Or(ids[tip], ui.ShortHash(tip))
}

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

func shortStackID(stack commitstack.Stack) string {
	if hash, ok := strings.CutPrefix(stack.ChangeID, "I"); ok {
		return "I" + ui.ShortHash(hash)
	}
	if version, hash, ok := strings.Cut(stack.PatchHash, ":"); ok {
		return version + ":" + ui.ShortHash(hash)
	}
	if first, last, ok := strings.Cut(stack.Key, ".."); ok {
		return ui.ShortHash(first) + ".." + ui.ShortHash(last)
	}
	return ui.ShortHash(stack.Key)
}
