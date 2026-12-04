package main

import (
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/Drznedaj/gde-je-macker/server/internal/config"
)

func TestSetupAdminTokenRules(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	env := func(m map[string]string) func(string) (string, bool) {
		return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
	}
	good := strings.Repeat("ab", 32)
	tests := []struct {
		name    string
		cfg     config.Config
		env     map[string]string
		wantErr bool
		wantOn  bool
	}{
		{"production without hash refuses to start", config.Config{Env: "production"}, nil, true, false},
		{"unset ENV without hash refuses to start", config.Config{Env: "development", EnvUnset: true}, nil, true, false},
		{"production with hash", config.Config{Env: "production"}, map[string]string{"ADMIN_TOKEN_HASH": good}, false, true},
		{"development without hash: admin off", config.Config{Env: "development"}, nil, false, false},
		{"test without hash: admin off", config.Config{Env: "test"}, nil, false, false},
		{"malformed hash is an error even in development", config.Config{Env: "development"}, map[string]string{"ADMIN_TOKEN_HASH": "secret"}, true, false},
		{"short hash is an error", config.Config{Env: "production"}, map[string]string{"ADMIN_TOKEN_HASH": "abcd"}, true, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h, err := setupAdmin(tc.cfg, env(tc.env), nil, nil, log)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			if (h != nil) != tc.wantOn {
				t.Errorf("handler present = %v, want %v", h != nil, tc.wantOn)
			}
		})
	}
}
