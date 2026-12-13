// Package config loads tillit's layered configuration.
package config

import (
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/nnutter/tillit/internal/repository"
)

// Config is the effective validation configuration.
type Config struct {
	Command  []string
	Triggers []Trigger
	Env      map[string]string
}

type document struct {
	Validate *validateDocument `json:"validate,omitzero"`
}

type validateDocument struct {
	// An empty command clears commands inherited from an earlier file.
	Command  *[]string          `json:"command,omitzero"`
	Triggers *[]string          `json:"triggers,omitzero"`
	Env      *map[string]string `json:"env,omitzero"`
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
	return apply(cfg, filepath.Join(root, ".tillit", "config.json"))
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
	return applyDocument(cfg, doc), nil
}

func loadExternal(gitDir string) (Config, error) {
	cfg := Config{Triggers: defaultTriggers()}
	home, err := os.UserHomeDir()
	if err != nil {
		return Config{}, err
	}
	cfg, err = apply(cfg, filepath.Join(home, ".config", "tillit", "config.json"))
	if err != nil {
		return Config{}, err
	}
	common, err := repository.CommonDir(gitDir)
	if err != nil {
		return Config{}, err
	}
	cfg, err = apply(cfg, filepath.Join(common, "tillit", "config.json"))
	if err != nil {
		return Config{}, err
	}
	if common != gitDir {
		cfg, err = apply(cfg, filepath.Join(gitDir, "tillit", "config.json"))
		if err != nil {
			return Config{}, err
		}
	}
	return cfg, nil
}

func apply(cfg Config, path string) (Config, error) {
	doc, err := readDocument(path)
	if err != nil {
		return Config{}, err
	}
	return applyDocument(cfg, doc), nil
}

func applyDocument(cfg Config, doc document) Config {
	if doc.Validate == nil {
		return cfg
	}
	if doc.Validate.Command != nil {
		cfg.Command = slices.Clone(*doc.Validate.Command)
	}
	if doc.Validate.Triggers != nil {
		cfg.Triggers = nil
		for _, value := range *doc.Validate.Triggers {
			cfg.Triggers = append(cfg.Triggers, Trigger(value))
		}
	}
	if doc.Validate.Env != nil {
		cfg.Env = maps.Clone(*doc.Validate.Env)
	}
	return cfg
}
