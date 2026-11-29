package status

import (
	"cmp"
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

func idForTip(ids map[string]string, tip string) string {
	return cmp.Or(ids[tip], ui.ShortHash(tip))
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
