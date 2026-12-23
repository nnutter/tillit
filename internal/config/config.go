// Package config loads tillit's layered configuration.
package config

import (
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nnutter/tillit/internal/repository"
)

// DefaultMaxValidations is the default number of validations that may run at
// once for a user.
const DefaultMaxValidations = 2

// Config is the effective validation configuration.
type Config struct {
	// Command mirrors Tiers[1] for compatibility with the single-command form.
	Command        []string
	Tiers          map[Tier][]string
	Triggers       []Trigger
	Env            map[string]string
	MaxValidations int
	Gortex         GortexConfig
}

// GortexConfig holds effective Gortex indexing configuration.
type GortexConfig struct {
	Enabled bool
	Track   []string
}

type document struct {
	Validate *validateDocument `json:"validate,omitzero"`
	Limits   *limitsDocument   `json:"limits,omitzero"`
	Gortex   *gortexDocument   `json:"gortex,omitzero"`
}

func (doc document) environment() *map[string]string {
	if doc.Validate == nil {
		return nil
	}
	return doc.Validate.Env
}

func (doc document) gortexEnabled() *bool {
	if doc.Gortex == nil {
		return nil
	}
	return doc.Gortex.Enabled
}

func (doc document) list(key string) *[]string {
	if key == gortexTrackKey {
		if doc.Gortex == nil {
			return nil
		}
		return doc.Gortex.Track
	}
	if doc.Validate == nil {
		return nil
	}
	if key == triggersKey {
		return doc.Validate.Triggers
	}
	if key == commandKey {
		return doc.Validate.Command
	}
	if tier, ok := parseTierCommandKey(key); ok {
		return doc.Validate.tierCommand(tier)
	}
	return nil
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
	if doc.Validate.empty() {
		doc.Validate = nil
	}
	return nil
}

func (doc *document) setGortexEnabled(value *bool) error {
	if value == nil {
		if doc.Gortex != nil {
			doc.Gortex.Enabled = nil
			if doc.Gortex.empty() {
				doc.Gortex = nil
			}
		}
		return nil
	}
	if doc.Gortex == nil {
		doc.Gortex = new(gortexDocument)
	}
	doc.Gortex.Enabled = new(*value)
	return nil
}

func (doc *document) setGortexTrack(values *[]string) error {
	if err := checkGortexTrackList(values); err != nil {
		return err
	}
	if values == nil {
		if doc.Gortex != nil {
			doc.Gortex.Track = nil
			if doc.Gortex.empty() {
				doc.Gortex = nil
			}
		}
		return nil
	}
	if doc.Gortex == nil {
		doc.Gortex = new(gortexDocument)
	}
	doc.Gortex.Track = values
	return nil
}

func (doc *document) setList(key string, values *[]string) error {
	if key == gortexTrackKey {
		return doc.setGortexTrack(values)
	}
	if key == triggersKey {
		if err := checkTriggerList(values); err != nil {
			return err
		}
	}
	if doc.Validate == nil {
		doc.Validate = new(validateDocument)
	}
	switch {
	case key == triggersKey:
		doc.Validate.Triggers = values
	case key == commandKey:
		doc.Validate.Command = values
	default:
		tier, ok := parseTierCommandKey(key)
		if !ok {
			return fmt.Errorf("unknown config key %q", key)
		}
		doc.Validate.setTierCommand(tier, values)
	}
	if doc.Validate.empty() {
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

type gortexDocument struct {
	Enabled *bool     `json:"enabled,omitzero"`
	Track   *[]string `json:"track,omitzero"`
}

func (doc gortexDocument) empty() bool {
	if doc.Enabled != nil {
		return false
	}
	return doc.Track == nil
}

type limitsDocument struct {
	MaxValidations *int `json:"max_validations,omitzero"`
}

type tierDocument struct {
	Command *[]string `json:"command,omitzero"`
}

type validateDocument struct {
	// An empty command clears commands inherited from an earlier file.
	Command  *[]string              `json:"-"`
	Triggers *[]string              `json:"-"`
	Env      *map[string]string     `json:"-"`
	Tiers    map[Tier]*tierDocument `json:"-"`
}

func (doc validateDocument) MarshalJSON() ([]byte, error) {
	fields := make(map[string]any)
	if doc.Command != nil {
		fields["command"] = *doc.Command
	}
	if doc.Triggers != nil {
		fields["triggers"] = *doc.Triggers
	}
	if doc.Env != nil {
		fields["env"] = *doc.Env
	}
	for tier, tierDoc := range doc.Tiers {
		if tierDoc != nil {
			fields[tierFieldName(tier)] = tierDoc
		}
	}
	return json.Marshal(fields, json.Deterministic(true))
}

func (doc *validateDocument) UnmarshalJSON(data []byte) error {
	var fields map[string]jsontext.Value
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	for name, raw := range fields {
		if err := doc.unmarshalField(name, raw); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return nil
}

func (doc validateDocument) empty() bool {
	if doc.Command != nil {
		return false
	}
	if doc.Triggers != nil {
		return false
	}
	if doc.Env != nil {
		return false
	}
	return len(doc.Tiers) == 0
}

func (doc *validateDocument) setTierCommand(tier Tier, values *[]string) {
	if values == nil {
		delete(doc.Tiers, tier)
		return
	}
	if doc.Tiers == nil {
		doc.Tiers = make(map[Tier]*tierDocument)
	}
	tierDoc := doc.Tiers[tier]
	if tierDoc == nil {
		tierDoc = new(tierDocument)
		doc.Tiers[tier] = tierDoc
	}
	tierDoc.Command = values
}

func (doc validateDocument) tierCommand(tier Tier) *[]string {
	tierDoc, ok := doc.Tiers[tier]
	if !ok {
		return nil
	}
	if tierDoc == nil {
		return nil
	}
	return tierDoc.Command
}

func (doc *validateDocument) unmarshalField(name string, raw jsontext.Value) error {
	switch name {
	case "command":
		return json.Unmarshal(raw, &doc.Command)
	case "triggers":
		return json.Unmarshal(raw, &doc.Triggers)
	case "env":
		return json.Unmarshal(raw, &doc.Env)
	}
	tierName, ok := strings.CutPrefix(name, "tier")
	if !ok {
		return nil
	}
	tier, ok := parseTierNumber(tierName)
	if !ok {
		return nil
	}
	tierDoc := new(tierDocument)
	if err := json.Unmarshal(raw, tierDoc); err != nil {
		return err
	}
	if doc.Tiers == nil {
		doc.Tiers = make(map[Tier]*tierDocument)
	}
	doc.Tiers[tier] = tierDoc
	return nil
}

// MarshalJSON encodes the effective configuration in the same shape as
// `tillit config show`.
func (cfg Config) MarshalJSON() ([]byte, error) {
	return json.Marshal(cfg.effectiveDocument(), json.Deterministic(true))
}

// UnmarshalJSON decodes the effective configuration document shape.
func (cfg *Config) UnmarshalJSON(data []byte) error {
	var doc document
	if err := json.Unmarshal(data, &doc); err != nil {
		return err
	}
	out := Config{
		Triggers:       defaultTriggers(),
		MaxValidations: DefaultMaxValidations,
		Gortex: GortexConfig{
			Enabled: defaultGortexEnabled(),
			Track:   defaultGortexTrack(),
		},
	}
	out = applyValidateDocument(out, doc.Validate)
	out = applyGortexDocument(out, doc.Gortex)
	out = applyLimitsDocument(out, doc.Limits)
	*cfg = out
	return nil
}

func (cfg Config) effectiveDocument() document {
	triggers := make([]string, 0, len(cfg.Triggers))
	for _, trigger := range cfg.Triggers {
		triggers = append(triggers, string(trigger))
	}
	doc := document{
		Validate: new(validateDocument),
		Limits:   new(limitsDocument{MaxValidations: new(cfg.MaxValidations)}),
		Gortex: new(gortexDocument{
			Enabled: new(cfg.Gortex.Enabled),
			Track:   new(slices.Clone(cfg.Gortex.Track)),
		}),
	}
	doc.Validate.Triggers = &triggers
	for tier, command := range cfg.Tiers {
		if len(command) == 0 {
			continue
		}
		commands := slices.Clone(command)
		doc.Validate.setTierCommand(tier, &commands)
	}
	if cfg.Env != nil {
		doc.Validate.Env = &cfg.Env
	}
	return doc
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
	cfg := Config{
		Triggers:       defaultTriggers(),
		MaxValidations: DefaultMaxValidations,
		Gortex: GortexConfig{
			Enabled: defaultGortexEnabled(),
			Track:   defaultGortexTrack(),
		},
	}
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
	cfg = applyGortexDocument(cfg, doc.Gortex)
	if allowLimits {
		cfg = applyLimitsDocument(cfg, doc.Limits)
	}
	return cfg, nil
}

func defaultGortexEnabled() bool {
	_, err := exec.LookPath("gortex")
	return err == nil
}

func applyGortexDocument(cfg Config, doc *gortexDocument) Config {
	if doc == nil {
		return cfg
	}
	if doc.Enabled != nil {
		cfg.Gortex.Enabled = *doc.Enabled
	}
	if doc.Track != nil {
		if len(*doc.Track) == 0 {
			cfg.Gortex.Track = defaultGortexTrack()
		} else {
			cfg.Gortex.Track = slices.Clone(*doc.Track)
		}
	}
	return cfg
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
	cfg = applyTierCommands(cfg, doc)
	cfg = syncCommand(cfg)
	cfg = applyTriggers(cfg, doc.Triggers)
	return applyEnv(cfg, doc.Env)
}

func applyTierCommands(cfg Config, doc *validateDocument) Config {
	if doc.Command != nil {
		cfg = setTierCommand(cfg, 1, *doc.Command)
	}
	for tier, tierDoc := range doc.Tiers {
		if tierDoc == nil {
			continue
		}
		if tierDoc.Command == nil {
			continue
		}
		cfg = setTierCommand(cfg, tier, *tierDoc.Command)
	}
	return cfg
}

func setTierCommand(cfg Config, tier Tier, command []string) Config {
	if cfg.Tiers == nil {
		cfg.Tiers = make(map[Tier][]string)
	}
	cfg.Tiers[tier] = slices.Clone(command)
	return cfg
}

func syncCommand(cfg Config) Config {
	if commands, ok := cfg.Tiers[1]; ok {
		cfg.Command = slices.Clone(commands)
		return cfg
	}
	cfg.Command = nil
	return cfg
}

func applyTriggers(cfg Config, values *[]string) Config {
	if values == nil {
		return cfg
	}
	cfg.Triggers = nil
	for _, value := range *values {
		cfg.Triggers = append(cfg.Triggers, Trigger(value))
	}
	return cfg
}

func applyEnv(cfg Config, values *map[string]string) Config {
	if values == nil {
		return cfg
	}
	cfg.Env = maps.Clone(*values)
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
