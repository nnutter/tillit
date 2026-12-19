// Package config loads tillit's layered configuration.
package config

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/nnutter/tillit/internal/repository"
)

// DefaultMaxValidations is the default number of validations that may run at
// once for a user.
const DefaultMaxValidations = 2

// Config is the effective validation configuration.
type Config struct {
	Command        []string
	Triggers       []Trigger
	Env            map[string]string
	MaxValidations int
}

type document struct {
	Validate *validateDocument `json:"validate,omitzero"`
	Limits   *limitsDocument   `json:"limits,omitzero"`
}

func (doc document) environment() *map[string]string {
	if doc.Validate == nil {
		return nil
	}
	return doc.Validate.Env
}

func (doc document) list(key string) *[]string {
	if doc.Validate == nil {
		return nil
	}
	if key == triggersKey {
		return doc.Validate.Triggers
	}
	return doc.Validate.Command
}

func (doc document) maxValidations() *int {
	if doc.Limits == nil {
		return nil
	}
	return doc.Limits.MaxValidations
}

func (doc *document) setEnvironment(values *map[string]string) error {
	if values != nil {
		if err := checkEnvironment(*values); err != nil {
			return err
		}
	}
	if doc.Validate == nil {
		doc.Validate = new(validateDocument)
	}
	doc.Validate.Env = values
	if *doc.Validate == (validateDocument{}) {
		doc.Validate = nil
	}
	return nil
}

func (doc *document) setList(key string, values *[]string) error {
	if key == triggersKey {
		if err := checkTriggerList(values); err != nil {
			return err
		}
	}
	if doc.Validate == nil {
		doc.Validate = new(validateDocument)
	}
	if key == triggersKey {
		doc.Validate.Triggers = values
	} else {
		doc.Validate.Command = values
	}
	if *doc.Validate == (validateDocument{}) {
		doc.Validate = nil
	}
	return nil
}

func (doc *document) setMaxValidations(value *int) error {
	if value == nil {
		doc.Limits = nil
		return nil
	}
	if err := checkMaxValidations(value); err != nil {
		return err
	}
	if doc.Limits == nil {
		doc.Limits = new(limitsDocument)
	}
	doc.Limits.MaxValidations = new(*value)
	return nil
}

type limitsDocument struct {
	MaxValidations *int `json:"max_validations,omitzero"`
}

type validateDocument struct {
	// An empty command clears commands inherited from an earlier file.
	Command  *[]string          `json:"command,omitzero"`
	Triggers *[]string          `json:"triggers,omitzero"`
	Env      *map[string]string `json:"env,omitzero"`
}

// Load reads the global, repository, worktree Git directory, and worktree root config files.
// A later file replaces only the fields it sets.
func Load(gitDir string) (Config, error) {
	root, err := repository.WorktreeRoot(gitDir)
	if err != nil {
		return Config{}, err
	}
	return LoadAt(gitDir, root)
}

// LoadAt merges external configuration from sourceGitDir with root's config.
func LoadAt(sourceGitDir, root string) (Config, error) {
	cfg, err := loadExternal(sourceGitDir)
	if err != nil {
		return Config{}, err
	}
	return apply(cfg, filepath.Join(root, ".tillit", "config.json"), false)
}

// LoadHistorical merges external settings with a historical root config, if present.
func LoadHistorical(sourceGitDir string, data []byte) (Config, error) {
	cfg, err := loadExternal(sourceGitDir)
	if err != nil {
		return cfg, err
	}
	if data == nil {
		return cfg, nil
	}
	doc, err := decodeDocument(data, ".tillit/config.json")
	if err != nil {
		return Config{}, err
	}
	cfg, err = applyDocument(cfg, doc, false)
	if err != nil {
		return Config{}, fmt.Errorf("read tillit config .tillit/config.json: %w", err)
	}
	return cfg, nil
}

func loadExternal(gitDir string) (Config, error) {
	cfg := Config{Triggers: defaultTriggers(), MaxValidations: DefaultMaxValidations}
	home, err := os.UserHomeDir()
	if err != nil {
		return Config{}, err
	}
	cfg, err = apply(cfg, filepath.Join(home, ".config", "tillit", "config.json"), true)
	if err != nil {
		return Config{}, err
	}
	common, err := repository.CommonDir(gitDir)
	if err != nil {
		return Config{}, err
	}
	cfg, err = apply(cfg, filepath.Join(common, "tillit", "config.json"), false)
	if err != nil {
		return Config{}, err
	}
	if common != gitDir {
		cfg, err = apply(cfg, filepath.Join(gitDir, "tillit", "config.json"), false)
		if err != nil {
			return Config{}, err
		}
	}
	return cfg, nil
}

func apply(cfg Config, path string, allowLimits bool) (Config, error) {
	doc, err := readDocument(path)
	if err != nil {
		return Config{}, err
	}
	result, err := applyDocument(cfg, doc, allowLimits)
	if err != nil {
		return Config{}, fmt.Errorf("read tillit config %s: %w", path, err)
	}
	return result, nil
}

func applyDocument(cfg Config, doc document, allowLimits bool) (Config, error) {
	if err := checkDocumentLimits(doc, allowLimits); err != nil {
		return Config{}, err
	}
	cfg = applyValidateDocument(cfg, doc.Validate)
	if allowLimits {
		cfg = applyLimitsDocument(cfg, doc.Limits)
	}
	return cfg, nil
}

func checkDocumentLimits(doc document, allowLimits bool) error {
	if doc.maxValidations() == nil {
		return nil
	}
	if allowLimits {
		return nil
	}
	return fmt.Errorf("config key %q is only allowed in the global configuration", maxValidationsKey)
}

func applyValidateDocument(cfg Config, doc *validateDocument) Config {
	if doc == nil {
		return cfg
	}
	if doc.Command != nil {
		cfg.Command = slices.Clone(*doc.Command)
	}
	if doc.Triggers != nil {
		cfg.Triggers = nil
		for _, value := range *doc.Triggers {
			cfg.Triggers = append(cfg.Triggers, Trigger(value))
		}
	}
	if doc.Env != nil {
		cfg.Env = maps.Clone(*doc.Env)
	}
	return cfg
}

func applyLimitsDocument(cfg Config, doc *limitsDocument) Config {
	if doc == nil {
		return cfg
	}
	if doc.MaxValidations == nil {
		return cfg
	}
	cfg.MaxValidations = *doc.MaxValidations
	return cfg
}
