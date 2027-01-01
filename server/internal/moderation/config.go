// Package moderation checks new and edited posts: cheap rules first, then Claude
// Haiku. A post stays public while pending; this package only decides what the
// alert may do later. Nothing is ever approved without a verdict (ADR 0008).
package moderation

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Rule actions: what a clear stage-1 hit does to the post.
const (
	ActionHeld     = "held"
	ActionRejected = "rejected"
)

// Term is one blocklist entry.
type Term struct {
	Term   string `yaml:"term"`
	Action string `yaml:"action"`
}

// Config is config/moderation.yaml.
type Config struct {
	Model string `yaml:"model"`
	LLM   struct {
		Timeout      time.Duration `yaml:"timeout"`
		DailyCap     int           `yaml:"daily_cap"`
		MaxPhotos    int           `yaml:"max_photos"`
		PhotoMaxSide int           `yaml:"photo_max_side"`
		MaxTokens    int           `yaml:"max_tokens"`
	} `yaml:"llm"`
	Retry struct {
		Backoff    []time.Duration `yaml:"backoff"`
		StaleAfter time.Duration   `yaml:"stale_after"`
	} `yaml:"retry"`
	Rules struct {
		Links struct {
			Max    int    `yaml:"max"`
			Action string `yaml:"action"`
		} `yaml:"links"`
		Phones struct {
			Max    int    `yaml:"max"`
			Action string `yaml:"action"`
		} `yaml:"phones"`
		Repeat struct {
			MinRun int    `yaml:"min_run"`
			Action string `yaml:"action"`
		} `yaml:"repeat"`
		Blocklist []Term `yaml:"blocklist"`
	} `yaml:"rules"`
}

//go:embed default_moderation.yaml
var defaultYAML []byte

// Default is the embedded copy of config/moderation.yaml. The container image
// holds only the binary, so the file cannot be read from disk there.
func Default() (Config, error) { return parse(defaultYAML) }

// LoadFile reads a moderation config from disk (MODERATION_CONFIG).
func LoadFile(path string) (Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read moderation config: %w", err)
	}
	return parse(b)
}

func parse(b []byte) (Config, error) {
	var c Config
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil {
		return Config{}, fmt.Errorf("parse moderation config: %w", err)
	}
	return c, c.validate()
}

func (c Config) validate() error {
	action := func(name, a string) error {
		if a != ActionHeld && a != ActionRejected {
			return fmt.Errorf("moderation config: %s action must be held or rejected", name)
		}
		return nil
	}
	switch {
	case strings.TrimSpace(c.Model) == "":
		return errors.New("moderation config: model is required")
	case c.LLM.Timeout <= 0 || c.LLM.DailyCap < 1 || c.LLM.MaxPhotos < 0 || c.LLM.MaxPhotos > 10 ||
		c.LLM.PhotoMaxSide < 64 || c.LLM.MaxTokens < 1000:
		return errors.New("moderation config: invalid llm settings")
	case len(c.Retry.Backoff) == 0 || c.Retry.StaleAfter <= 0:
		return errors.New("moderation config: invalid retry settings")
	case c.Rules.Links.Max < 0 || c.Rules.Phones.Max < 0 || c.Rules.Repeat.MinRun < 2:
		return errors.New("moderation config: invalid rule limits")
	}
	for _, d := range c.Retry.Backoff {
		if d <= 0 {
			return errors.New("moderation config: invalid retry backoff")
		}
	}
	for name, a := range map[string]string{"links": c.Rules.Links.Action, "phones": c.Rules.Phones.Action, "repeat": c.Rules.Repeat.Action} {
		if err := action(name, a); err != nil {
			return err
		}
	}
	for _, t := range c.Rules.Blocklist {
		if normalize(t.Term) == "" {
			return errors.New("moderation config: empty blocklist term")
		}
		if err := action("blocklist", t.Action); err != nil {
			return err
		}
	}
	return nil
}
