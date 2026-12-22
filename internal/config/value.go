package config

import (
	json "encoding/json/v2"
	"fmt"
)

// Value is one configuration value in the shape its key stores.
type Value struct {
	// List holds the elements of a list key.
	List []string
	// Env holds the variables of a dictionary key.
	Env map[string]string
	// Int holds the value of an integer key.
	Int *int
	// Bool holds the value of a boolean key.
	Bool *bool
}

// ParseSetValue reads the JSON text for key into a value.
func ParseSetValue(key, text string) (Value, error) {
	kind, err := kindOf(key)
	if err != nil {
		return Value{}, err
	}
	switch kind {
	case dictionaryKind:
		return parseEnvironment(key, text)
	case listKind:
		return parseList(key, text)
	case integerKind:
		return parseInteger(key, text)
	case booleanKind:
		return parseBoolean(key, text)
	default:
		return Value{}, fmt.Errorf("config key %q has an unknown shape", key)
	}
}

func parseBoolean(key, text string) (Value, error) {
	var value *bool
	if err := json.Unmarshal([]byte(text), &value); err != nil {
		return Value{}, fmt.Errorf("config key %q needs a boolean: %w", key, err)
	}
	if value == nil {
		return Value{}, fmt.Errorf("config key %q needs a boolean", key)
	}
	return Value{Bool: value}, nil
}

func parseInteger(key, text string) (Value, error) {
	var value *int
	if err := json.Unmarshal([]byte(text), &value); err != nil {
		return Value{}, fmt.Errorf("config key %q needs a positive integer: %w", key, err)
	}
	if value == nil {
		return Value{}, fmt.Errorf("config key %q needs a positive integer", key)
	}
	if err := checkMaxValidations(value); err != nil {
		return Value{}, err
	}
	return Value{Int: value}, nil
}

func parseList(key, text string) (Value, error) {
	values, err := parseJSONList(key, text)
	if err != nil {
		return Value{}, err
	}
	switch key {
	case triggersKey:
		if err := checkTriggers(values); err != nil {
			return Value{}, err
		}
	case gortexTrackKey:
		if err := checkGortexTrack(values); err != nil {
			return Value{}, err
		}
	}
	return Value{List: values}, nil
}

func parseEnvironment(key, text string) (Value, error) {
	var values map[string]string
	if err := json.Unmarshal([]byte(text), &values); err != nil {
		return Value{}, fmt.Errorf("config key %q needs a JSON object of strings: %w", key, err)
	}
	if values == nil {
		return Value{}, fmt.Errorf("config key %q needs a JSON object of strings", key)
	}
	if err := checkEnvironment(values); err != nil {
		return Value{}, err
	}
	return Value{Env: values}, nil
}

func parseJSONList(key, text string) ([]string, error) {
	var values []string
	if err := json.Unmarshal([]byte(text), &values); err != nil {
		return nil, fmt.Errorf("config key %q needs a JSON array of strings: %w", key, err)
	}
	if values == nil {
		return nil, fmt.Errorf("config key %q needs a JSON array of strings", key)
	}
	return values, nil
}
