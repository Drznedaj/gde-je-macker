//go:build e2e

package main

import (
	"context"
	"log/slog"
	"net"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/Drznedaj/gde-je-macker/server/internal/moderation"
	"github.com/Drznedaj/gde-je-macker/server/internal/posts"
	"github.com/Drznedaj/gde-je-macker/server/internal/push"
	"github.com/Drznedaj/gde-je-macker/server/internal/stats"
)

// The browser-test build (story 092, ADR 0012): go build -tags e2e. Only this build reads E2E_* variables.
// It refuses to start unless ENV=test, and the fake services must be on this machine (loopback).

func e2eCheckEnv() {
	if os.Getenv("E2E_ALLOW") != "1" || os.Getenv("ENV") != "test" {
		panic("e2e build: refuses to run unless ENV=test and E2E_ALLOW=1")
	}
}

// e2eLoopback returns the value of name, or "" when unset. It panics when the host is not this machine.
func e2eLoopback(name string) string {
	v := os.Getenv(name)
	if v == "" {
		return ""
	}
	host := v
	if strings.Contains(v, "://") {
		u, err := url.Parse(v)
		if err != nil {
			panic("e2e build: bad " + name)
		}
		host = u.Host
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if host != "127.0.0.1" && host != "localhost" && host != "::1" {
		panic("e2e build: " + name + " must point to this machine")
	}
	return v
}

func e2eAIBaseURL() string {
	e2eCheckEnv()
	return e2eLoopback("E2E_AI_URL")
}

func e2eNewPusher(keys push.Keys, subject string, log *slog.Logger) (*push.Sender, error) {
	e2eCheckEnv()
	if addr := e2eLoopback("E2E_PUSH_ADDR"); addr != "" {
		return push.NewForE2E(keys, subject, log, addr)
	}
	return push.New(keys, subject, log)
}

func e2eRelaxAlerts(a *push.Alerts) {
	e2eCheckEnv()
	if a != nil && os.Getenv("E2E_RELAX_LIMITS") == "1" {
		a.E2ERelaxLimits()
	}
}

func e2eRelax(h *posts.Handler) {
	e2eCheckEnv()
	if os.Getenv("E2E_RELAX_LIMITS") == "1" {
		h.E2ERelaxLimits()
	}
}

// e2eFastHealth shortens the moderation health window, its cache and the AI retry delay to about a second.
func e2eFastHealth(w *moderation.Worker) {
	e2eCheckEnv()
	if os.Getenv("E2E_FAST_WORKERS") == "1" {
		w.SetHealthTiming(time.Second, 200*time.Millisecond, time.Second)
	}
}

// e2eFlushStats writes the statistics totals twice a second, so a test need not wait a minute for the saved row.
func e2eFlushStats(ctx context.Context, c *stats.Collector) {
	e2eCheckEnv()
	if os.Getenv("E2E_FAST_WORKERS") != "1" {
		return
	}
	go func() {
		t := time.NewTicker(500 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				c.Flush(ctx)
			}
		}
	}()
}

func workerTick() time.Duration {
	e2eCheckEnv()
	if os.Getenv("E2E_FAST_WORKERS") == "1" {
		return 500 * time.Millisecond
	}
	return 10 * time.Second
}
