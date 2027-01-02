//go:build !e2e

package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/Drznedaj/gde-je-macker/server/internal/moderation"
	"github.com/Drznedaj/gde-je-macker/server/internal/posts"
	"github.com/Drznedaj/gde-je-macker/server/internal/push"
	"github.com/Drznedaj/gde-je-macker/server/internal/stats"
)

// The normal build: none of the browser-test switches exist. Nothing here reads an environment variable,
// and the e2e hook files are not compiled (build tag "e2e", story 092, ADR 0012).

func e2eAIBaseURL() string { return "" }

func e2eNewPusher(keys push.Keys, subject string, log *slog.Logger) (*push.Sender, error) {
	return push.New(keys, subject, log)
}

func e2eRelax(*posts.Handler) {}

func e2eFastHealth(*moderation.Worker) {}

func e2eRelaxAlerts(*push.Alerts) {}

func e2eFlushStats(context.Context, *stats.Collector) {}

// workerTick is how often the moderation and alert workers look for work.
func workerTick() time.Duration { return 10 * time.Second }
