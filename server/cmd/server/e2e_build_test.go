//go:build !e2e

package main

// Story 092 (ADR 0012): the browser-test switches exist only in a binary built with -tags e2e. This test builds
// the server both ways and looks inside the files: the normal binary must hold none of the switch names, and the
// e2e binary must hold all of them (so the test cannot pass because it looks for the wrong words).

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

var e2eSwitches = []string{"E2E_AI_URL", "E2E_PUSH_ADDR", "E2E_RELAX_LIMITS", "E2E_FAST_WORKERS", "E2ERelaxLimits", "NewForE2E"}

func buildServer(t *testing.T, tags string) []byte {
	t.Helper()
	out := filepath.Join(t.TempDir(), "server")
	cmd := exec.Command("go", "build", "-tags", tags, "-o", out, ".")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build -tags %q failed: %v\n%s", tags, err, b)
	}
	bin, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	return bin
}

func TestNormalBuildHasNoE2ESwitch(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the server twice")
	}
	normal := buildServer(t, "nodynamic")
	for _, s := range e2eSwitches {
		if bytes.Contains(normal, []byte(s)) {
			t.Errorf("the normal server binary contains %q: a browser-test switch leaked into production", s)
		}
	}
	e2e := buildServer(t, "nodynamic,e2e")
	for _, s := range e2eSwitches {
		if !bytes.Contains(e2e, []byte(s)) {
			t.Errorf("the e2e binary does not contain %q: this test looks for the wrong word", s)
		}
	}
}

func TestNormalBuildHooksAreOff(t *testing.T) {
	t.Setenv("E2E_AI_URL", "http://127.0.0.1:1")
	t.Setenv("E2E_RELAX_LIMITS", "1")
	if got := e2eAIBaseURL(); got != "" {
		t.Errorf("normal build read E2E_AI_URL: %q", got)
	}
}
