package config

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	commandKey        = "validate.command"
	triggersKey       = "validate.triggers"
	envKey            = "validate.env"
	maxValidationsKey = "limits.max_validations"
	gortexEnabledKey  = "gortex.enabled"
	gortexTrackKey    = "gortex.track"
)

// Tier identifies one validation tier. Tier 0 is reserved for pre-commit hooks.
type Tier int

func (t Tier) String() string { return strconv.Itoa(int(t)) }

func parseTierNumber(value string) (Tier, bool) {
	if value == "" {
		return 0, false
	}
	for _, r := range value {
		if !isASCIIDigit(r) {
			return 0, false
		}
	}
	number, err := strconv.Atoi(value)
	if err != nil {
		return 0, false
	}
	if number < 0 {
		return 0, false
	}
	return Tier(number), true
}

func isASCIIDigit(r rune) bool {
	if r < '0' {
		return false
	}
	return r <= '9'
}

func parseTierCommandKey(key string) (Tier, bool) {
	rest, ok := strings.CutPrefix(key, "validate.tier")
	if !ok {
		return 0, false
	}
	number, ok := strings.CutSuffix(rest, ".command")
	if !ok {
		return 0, false
	}
	return parseTierNumber(number)
}

func tierFieldName(tier Tier) string { return "tier" + tier.String() }

// valueKind distinguishes the value shape a configuration key stores.
type valueKind int

const (
	listKind valueKind = iota
	dictionaryKind
	integerKind
	booleanKind
)

func kindOf(key string) (valueKind, error) {
	if _, ok := parseTierCommandKey(key); ok {
		return listKind, nil
	}
	switch key {
	case commandKey, gortexTrackKey, triggersKey:
		return listKind, nil
	case envKey:
		return dictionaryKind, nil
	case maxValidationsKey:
		return integerKind, nil
	case gortexEnabledKey:
		return booleanKind, nil
	}
	if key == "auditor" || strings.HasPrefix(key, "auditor.") {
		return 0, fmt.Errorf("config key %q was removed; use validate instead of auditor", key)
	}
	return 0, fmt.Errorf("unknown config key %q", key)
}

// Trigger selects a stack identity to match against a validation run.
type Trigger string

const (
	TriggerChange  Trigger = "change"
	TriggerCode    Trigger = "code"
	TriggerCommits Trigger = "commits"
)

func defaultTriggers() []Trigger {
	return []Trigger{TriggerChange, TriggerCode}
}

func defaultGortexTrack() []string {
	return []string{"."}
}

func checkGortexTrackList(values *[]string) error {
	if values == nil {
		return nil
	}
	return checkGortexTrack(*values)
}

func checkGortexTrack(values []string) error {
	for _, value := range values {
		if err := checkGortexTrackPath(value); err != nil {
			return err
		}
	}
	return nil
}

func checkGortexTrackPath(value string) error {
	if value == "" {
		return fmt.Errorf("config key %q has an empty path", gortexTrackKey)
	}
	if strings.ContainsRune(value, 0) {
		return fmt.Errorf("config key %q has a NUL byte in path %q", gortexTrackKey, value)
	}
	if filepath.IsAbs(value) {
		return fmt.Errorf("config key %q path %q must be relative to the worktree root", gortexTrackKey, value)
	}
	clean := filepath.Clean(value)
	if clean != "." {
		if !filepath.IsLocal(clean) {
			return fmt.Errorf("config key %q path %q must stay within the worktree root", gortexTrackKey, value)
		}
	}
	return nil
}

func checkTriggerList(values *[]string) error {
	if values == nil {
		return nil
	}
	return checkTriggers(*values)
}

func checkTriggers(values []string) error {
	if len(values) == 0 {
		return fmt.Errorf("config key %q needs a nonempty array of triggers", triggersKey)
	}
	for _, value := range values {
		switch Trigger(value) {
		case TriggerChange, TriggerCode, TriggerCommits:
		default:
			return fmt.Errorf("config key %q has unknown trigger %q", triggersKey, value)
		}
	}
	return nil
}

func checkMaxValidations(value *int) error {
	if value == nil {
		return nil
	}
	if *value < 1 {
		return fmt.Errorf("config key %q must be at least 1", maxValidationsKey)
	}
	return nil
}

// Keys returns the recognized configuration keys.
func Keys() []string {
	return []string{
		gortexEnabledKey, gortexTrackKey,
		commandKey, envKey, maxValidationsKey, triggersKey,
		"validate.tier1.command", "validate.tier2.command", "validate.tier3.command",
	}
}

// checkEnvironment rejects variable names and values that a child process
// environment cannot represent.
func checkEnvironment(values map[string]string) error {
	for name, value := range values {
		if name == "" || strings.ContainsAny(name, "=\x00") {
			return fmt.Errorf("config key %q has invalid variable name %q", envKey, name)
		}
		if strings.ContainsRune(value, 0) {
			return fmt.Errorf("config key %q has a NUL byte in the value of %q", envKey, name)
		}
	}
	return nil
}
