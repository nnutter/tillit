package validator

import "github.com/nnutter/commitstack"

// IdentityStatus compares the current stack with its validation history.
type IdentityStatus struct {
	Change  string `json:"change"`
	Code    string `json:"code"`
	Commits string `json:"commits"`
	Warning string `json:"warning,omitempty"`
}

func compareValidationIdentities(stack commitstack.Stack, run validationRun, isBase bool) IdentityStatus {
	status := IdentityStatus{
		Change:  compareIdentity(stack.ChangeID, run.changeID),
		Code:    compareCodeIdentity(stack, run),
		Commits: compareIdentity(stack.Key, run.stackKey),
	}
	if !isBase {
		if stack.ChangeID == "" {
			status.Warning = "Change-Id is missing"
		}
	}
	return status
}

func compareCodeIdentity(stack commitstack.Stack, run validationRun) string {
	switch {
	case stack.PatchHash == "":
		return "—"
	case run.patchHash == "":
		return "new"
	case stack.PatchHash != run.patchHash:
		return "stale"
	case messageHashChanged(stack.MessageHash, run.messageHash):
		return "stale"
	default:
		return "ok"
	}
}

func messageHashChanged(current, recorded string) bool {
	if current == "" {
		return false
	}
	return current != recorded
}

func compareIdentity(current, recorded string) string {
	switch {
	case current == "":
		return "—"
	case recorded == "":
		return "new"
	case current == recorded:
		return "ok"
	default:
		return "stale"
	}
}
