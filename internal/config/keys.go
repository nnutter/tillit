package config

import (
	"fmt"
	"strings"
)

const (
	commandKey  = "validate.command"
	triggersKey = "validate.triggers"
)

// Trigger selects a stack identity to match against a validation run.
type Trigger string

const (
	TriggerChange  Trigger = "change"
	TriggerCode    Trigger = "code"
	TriggerCommits Trigger = "commits"
)

func allTriggers() []Trigger {
	return []Trigger{TriggerChange, TriggerCode, TriggerCommits}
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

// Keys returns the recognized configuration keys.
func Keys() []string {
	return []string{commandKey, triggersKey}
}

func checkKey(key string) error {
	switch key {
	case commandKey, triggersKey:
		return nil
	}
	if key == "auditor" || strings.HasPrefix(key, "auditor.") {
		return fmt.Errorf("config key %q was removed; use validate instead of auditor", key)
	}
	return fmt.Errorf("unknown config key %q", key)
}
