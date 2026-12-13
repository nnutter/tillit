package config

import (
	"fmt"
	"strings"
)

const (
	commandKey  = "validate.command"
	triggersKey = "validate.triggers"
	envKey      = "validate.env"
)

// valueKind distinguishes the value shape a configuration key stores.
type valueKind int

const (
	listKind valueKind = iota
	dictionaryKind
)

func kindOf(key string) (valueKind, error) {
	switch key {
	case commandKey, triggersKey:
		return listKind, nil
	case envKey:
		return dictionaryKind, nil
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
	return []string{commandKey, envKey, triggersKey}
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
