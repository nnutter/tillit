package config

import (
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nnutter/tillit/internal/repository"
)

// Scope chooses a config file. ScopeEffective is the merged settings.
type Scope string

const (
	ScopeEffective    Scope = "effective"
	ScopeGlobal       Scope = "global"
	ScopeRepository   Scope = "repository"
	ScopeWorktree     Scope = "worktree"
	ScopeWorktreeRoot Scope = "worktree-root"
)

// Show formats one config file, or the merged settings for ScopeEffective.
func Show(gitDir string, scope Scope) (string, error) {
	doc, err := documentFor(gitDir, scope)
	if err != nil {
		return "", err
	}
	return formatJSON(doc)
}

// Get prints one list element per line, or a dictionary as JSON.
func Get(gitDir string, scope Scope, key string) (string, error) {
	kind, err := kindOf(key)
	if err != nil {
		return "", err
	}
	doc, err := documentFor(gitDir, scope)
	if err != nil {
		return "", err
	}
	switch kind {
	case dictionaryKind:
		values := doc.environment()
		if values == nil {
			return "", unset(key)
		}
		return formatEnvironment(*values)
	case listKind:
		command := doc.list(key)
		if command == nil {
			return "", unset(key)
		}
		if len(*command) == 0 {
			return "", nil
		}
		return strings.Join(*command, "\n") + "\n", nil
	default:
		return "", fmt.Errorf("config key %q has an unknown shape", key)
	}
}

// Set replaces a value in one config file.
func Set(gitDir string, scope Scope, key string, value Value) error {
	kind, err := kindOf(key)
	if err != nil {
		return err
	}
	return update(gitDir, scope, func(doc *document) error {
		switch kind {
		case dictionaryKind:
			if value.Env == nil {
				return fmt.Errorf("config key %q needs a JSON object of strings", key)
			}
			return doc.setEnvironment(new(maps.Clone(value.Env)))
		case listKind:
			if len(value.List) == 0 {
				return fmt.Errorf("config key %q needs a value", key)
			}
			return doc.setList(key, new(slices.Clone(value.List)))
		default:
			return fmt.Errorf("config key %q has an unknown shape", key)
		}
	})
}

// Append adds one list element.
func Append(gitDir string, scope Scope, key, value string) error {
	kind, err := kindOf(key)
	if err != nil {
		return err
	}
	if kind == dictionaryKind {
		return fmt.Errorf("config key %q takes a JSON object of strings; use set", key)
	}
	return update(gitDir, scope, func(doc *document) error {
		var command []string
		if current := doc.list(key); current != nil {
			command = *current
		}
		return doc.setList(key, new(append(command, value)))
	})
}

// Remove deletes a key or all matching list elements when hasValue is set.
func Remove(gitDir string, scope Scope, key, value string, hasValue bool) error {
	kind, err := kindOf(key)
	if err != nil {
		return err
	}
	if kind == dictionaryKind {
		if hasValue {
			return fmt.Errorf("config key %q takes no element values; remove it without a value", key)
		}
		return update(gitDir, scope, func(doc *document) error {
			if doc.environment() == nil {
				return unset(key)
			}
			return doc.setEnvironment(nil)
		})
	}
	return update(gitDir, scope, func(doc *document) error {
		current := doc.list(key)
		if current == nil {
			return unset(key)
		}
		if !hasValue {
			return doc.setList(key, nil)
		}
		if !slices.Contains(*current, value) {
			return fmt.Errorf("config key %q has no match for %q", key, value)
		}
		command := slices.DeleteFunc(*current, func(arg string) bool { return arg == value })
		return doc.setList(key, &command)
	})
}

func documentFor(gitDir string, scope Scope) (document, error) {
	if scope != ScopeEffective {
		return readScope(gitDir, scope)
	}
	cfg, err := Load(gitDir)
	if err != nil {
		return document{}, err
	}
	triggers := make([]string, 0, len(cfg.Triggers))
	for _, trigger := range cfg.Triggers {
		triggers = append(triggers, string(trigger))
	}
	doc := document{Validate: new(validateDocument{Triggers: &triggers})}
	if len(cfg.Command) > 0 {
		doc.Validate.Command = &cfg.Command
	}
	if cfg.Env != nil {
		doc.Validate.Env = &cfg.Env
	}
	return doc, nil
}

func readScope(gitDir string, scope Scope) (document, error) {
	path, err := scopePath(gitDir, scope)
	if err != nil {
		return document{}, err
	}
	return readDocument(path)
}

func readDocument(path string) (document, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return document{}, nil
	}
	if err != nil {
		return document{}, err
	}
	return decodeDocument(data, path)
}

func decodeDocument(data []byte, path string) (document, error) {
	var doc document
	if err := json.Unmarshal(data, &doc); err != nil {
		return document{}, fmt.Errorf("read tillit config %s: %w", path, err)
	}
	var envelope struct {
		Auditor  jsontext.Value `json:"auditor"`
		Validate struct {
			Triggers jsontext.Value `json:"triggers"`
		} `json:"validate"`
	}
	if err := json.Unmarshal(data, &envelope); err != nil {
		return document{}, fmt.Errorf("read tillit config %s: %w", path, err)
	}
	if len(envelope.Auditor) > 0 {
		return document{}, fmt.Errorf("read tillit config %s: auditor section was removed; move its settings to validate", path)
	}
	if len(envelope.Validate.Triggers) > 0 {
		var triggers []string
		if values := doc.list(triggersKey); values != nil {
			triggers = *values
		}
		if err := checkTriggers(triggers); err != nil {
			return document{}, fmt.Errorf("read tillit config %s: %w", path, err)
		}
	}
	if values := doc.environment(); values != nil {
		if err := checkEnvironment(*values); err != nil {
			return document{}, fmt.Errorf("read tillit config %s: %w", path, err)
		}
	}
	return doc, nil
}

func update(gitDir string, scope Scope, fn func(*document) error) error {
	path, err := scopePath(gitDir, scope)
	if err != nil {
		return err
	}
	doc, err := readDocument(path)
	if err != nil {
		return err
	}
	if err := fn(&doc); err != nil {
		return err
	}
	return writeDocument(path, doc)
}

func scopePath(gitDir string, scope Scope) (string, error) {
	switch scope {
	case ScopeGlobal:
		return globalPath()
	case ScopeRepository:
		return repositoryPath(gitDir)
	case ScopeWorktree:
		return filepath.Join(gitDir, "tillit", "config.json"), nil
	case ScopeWorktreeRoot:
		return worktreeRootPath(gitDir)
	default:
		return "", fmt.Errorf("config scope %q is not global, repository, worktree, or worktree-root", scope)
	}
}

func worktreeRootPath(gitDir string) (string, error) {
	root, err := repository.WorktreeRoot(gitDir)
	if err != nil {
		return "", err
	}
	return filepath.Join(root, ".tillit", "config.json"), nil
}

func globalPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "tillit", "config.json"), nil
}

func repositoryPath(gitDir string) (string, error) {
	common, err := repository.CommonDir(gitDir)
	if err != nil {
		return "", err
	}
	return filepath.Join(common, "tillit", "config.json"), nil
}

func formatJSON(doc document) (string, error) {
	body, err := json.Marshal(&doc, jsontext.WithIndent("  "), json.Deterministic(true))
	if err != nil {
		return "", err
	}
	return string(body) + "\n", nil
}

func formatEnvironment(values map[string]string) (string, error) {
	body, err := json.Marshal(values, json.Deterministic(true))
	if err != nil {
		return "", err
	}
	return string(body) + "\n", nil
}

func writeDocument(path string, doc document) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	body, err := formatJSON(doc)
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		return fmt.Errorf("write tillit config %s: %w", path, err)
	}
	return nil
}

func unset(key string) error {
	return fmt.Errorf("config key %q is unset", key)
}
