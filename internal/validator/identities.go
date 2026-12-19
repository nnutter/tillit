package validator

import (
	"slices"

	"github.com/nnutter/commitstack"
)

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

func aggregateValidationIdentities(stack commitstack.Stack, runs []validationRun, isBase bool) IdentityStatus {
	if len(runs) == 0 {
		return compareValidationIdentities(stack, validationRun{}, isBase)
	}
	statuses := make([]IdentityStatus, 0, len(runs))
	for _, run := range runs {
		statuses = append(statuses, compareValidationIdentities(stack, run, isBase))
	}
	if len(statuses) == 1 {
		return statuses[0]
	}
	return IdentityStatus{
		Change:  combineIdentityValues(identityValues(statuses, func(status IdentityStatus) string { return status.Change })),
		Code:    combineIdentityValues(identityValues(statuses, func(status IdentityStatus) string { return status.Code })),
		Commits: combineIdentityValues(identityValues(statuses, func(status IdentityStatus) string { return status.Commits })),
		Warning: statuses[0].Warning,
	}
}

func identityValues(statuses []IdentityStatus, pick func(IdentityStatus) string) []string {
	values := make([]string, 0, len(statuses))
	for _, status := range statuses {
		values = append(values, pick(status))
	}
	return values
}

func combineIdentityValues(values []string) string {
	if slices.Contains(values, "stale") {
		return "stale"
	}
	if slices.Contains(values, "new") {
		return "new"
	}
	if slices.Contains(values, "—") {
		return "—"
	}
	if allIdentityValues(values, "ok") {
		return "ok"
	}
	return values[0]
}

func allIdentityValues(values []string, want string) bool {
	for _, value := range values {
		if value != want {
			return false
		}
	}
	return len(values) > 0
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
