package main

import (
	"io"
	"log/slog"
	"testing"

	"github.com/Drznedaj/gde-je-macker/server/internal/config"
)

func TestSetupModerationKeyRules(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	env := func(m map[string]string) func(string) (string, bool) {
		return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
	}
	tests := []struct {
		name    string
		cfg     config.Config
		env     map[string]string
		wantErr bool
	}{
		{"production without key refuses to start", config.Config{Env: "production"}, nil, true},
		{"unset ENV without key refuses to start", config.Config{Env: "development", EnvUnset: true}, nil, true},
		{"production with key", config.Config{Env: "production"}, map[string]string{"ANTHROPIC_API_KEY": "k"}, false},
		{"development uses the stub", config.Config{Env: "development"}, nil, false},
		{"test uses the stub", config.Config{Env: "test"}, nil, false},
		{"bad config file is an error", config.Config{Env: "development"}, map[string]string{"MODERATION_CONFIG": "/nonexistent.yaml"}, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := setupModeration(tc.cfg, env(tc.env), nil, nil, log)
			if (err != nil) != tc.wantErr {
				t.Errorf("err = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}
