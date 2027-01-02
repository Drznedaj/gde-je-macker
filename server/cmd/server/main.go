// Command server runs the Gde je Mačker API.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/Drznedaj/gde-je-macker/server/internal/admin"
	"github.com/Drznedaj/gde-je-macker/server/internal/alerts"
	"github.com/Drznedaj/gde-je-macker/server/internal/config"
	"github.com/Drznedaj/gde-je-macker/server/internal/db"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Drznedaj/gde-je-macker/server/internal/httpapi"
	"github.com/Drznedaj/gde-je-macker/server/internal/moderation"
	"github.com/Drznedaj/gde-je-macker/server/internal/posts"
	"github.com/Drznedaj/gde-je-macker/server/internal/push"
	"github.com/Drznedaj/gde-je-macker/server/internal/stats"
	"github.com/Drznedaj/gde-je-macker/server/internal/storage"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(log); err != nil {
		log.Error("server failed", "error", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	cfg, err := config.FromEnv()
	if err != nil {
		return err
	}
	if cfg.EnvUnset {
		log.Warn("ENV is not set, assuming development; set ENV to development, test or production")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	scfg, err := storage.LoadConfig(os.LookupEnv, cfg.PhotoDir)
	if err != nil {
		return err
	}
	files, err := storage.New(scfg)
	if err != nil {
		return err
	}
	log.Info("photo storage", "driver", scfg.Driver) // never log endpoint credentials

	api := posts.New(pool, files, log)
	if err := requireUploads(cfg.Env, api.UploadsAvailable()); err != nil {
		return err
	}
	api.SetChipKey(cfg.ChipHMACKey)
	api.SetTrustedProxies(cfg.TrustedProxies)
	api.SetPhotoConcurrency(cfg.PhotoConcurrency)
	api.SetMediaConcurrency(cfg.MediaMaxConcurrent)
	api.SetEndpointCheck(push.AllowedEndpoint)
	e2eRelax(api) // no-op in the normal build (story 092)
	if u, _ := os.LookupEnv("SITE_URL"); strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "http://localhost") {
		api.SetSiteURL(u) // absolute URLs in the share pages; default https://gdejemacker.rs
	}
	sweepDisallowedEndpoints(ctx, api, pool, log)
	sender, err := setupPush(cfg, api, log)
	if err != nil {
		return err
	}
	if err := setupAlertWorker(ctx, cfg, pool, sender, log); err != nil {
		return err
	}
	go api.RunExpiry(ctx, time.Minute)
	worker, err := setupModeration(cfg, os.LookupEnv, pool, files, log)
	if err != nil {
		return err
	}
	e2eFastHealth(worker) // no-op in the normal build (story 092)
	go worker.Run(ctx, workerTick())
	alerts := setupAlerts(ctx, cfg, push.NewSubStore(pool), log)
	e2eRelaxAlerts(alerts) // no-op in the normal build (story 092)
	adm, err := setupAdmin(cfg, os.LookupEnv, pool, files, log)
	if err != nil {
		return err
	}
	if adm != nil {
		adm.SetOwnerNotifier(api.NotifyOwner) // approving a held message pushes the owner
	}

	collector := stats.New(stats.PgStore{Pool: pool}, log)
	collector.SetTrustedProxies(cfg.TrustedProxies)
	e2eFlushStats(ctx, collector) // no-op in the normal build (story 092)
	statsDone := make(chan struct{})
	go func() { collector.Run(ctx); close(statsDone) }() // flushes once a minute and at shutdown

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler: httpapi.NewRouterWithRoot(pool, log, func(v1 *http.ServeMux) {
			mountV1(cfg, api, alerts, adm, collector)(v1)
			worker.MountHealth(v1)
		}, api.MountRoot),
		ReadHeaderTimeout: cfg.ReadHeaderTimeout,
		ReadTimeout:       cfg.ReadTimeout,
		WriteTimeout:      cfg.WriteTimeout,
		IdleTimeout:       cfg.IdleTimeout,
	}
	log.Info("listening", "port", cfg.Port)
	err = serve(ctx, srv, nil, cfg.ShutdownTimeout, log)
	stop() // makes the collector do its last flush before the pool closes
	select {
	case <-statsDone:
	case <-time.After(10 * time.Second):
	}
	return err
}

// requireUploads makes production refuse to start when the photo upload spool
// directory is unusable (for example a read-only container without a /tmp
// tmpfs). Development and test keep the warning and the 503 answers.
func requireUploads(env string, ok bool) error {
	if env == "production" && !ok {
		return errors.New("photo upload spool directory is unusable (read-only container without a writable /tmp? see docs/deploy.md); refusing to start in production")
	}
	return nil
}

// sweepDisallowedEndpoints runs once at startup: alert subscriptions and owner-push
// endpoints on hosts that are not on the push allowlist are deleted (rows saved
// before the allowlist existed). Only the counts are logged, never an endpoint.
func sweepDisallowedEndpoints(ctx context.Context, api *posts.Handler, pool *pgxpool.Pool, log *slog.Logger) {
	// A broken allowlist (nothing allowed) must not wipe every subscription.
	if !push.AllowedEndpoint("https://fcm.googleapis.com/fcm/send/x") {
		log.Error("push allowlist rejects a known push host: endpoint sweep skipped")
		return
	}
	subs, err := push.SweepDisallowedSubscriptions(ctx, pool, push.AllowedEndpoint, "")
	if err != nil {
		log.Warn("alert subscription allowlist sweep failed", "reason", httpapi.SafeErr(err))
	} else if subs > 0 {
		log.Info("alert subscriptions on disallowed hosts deleted", "count", subs)
	}
	owner, err := api.SweepOwnerPush(ctx)
	if err != nil {
		log.Warn("owner push allowlist sweep failed", "reason", httpapi.SafeErr(err))
	} else if owner > 0 {
		log.Info("owner push endpoints on disallowed hosts deleted", "count", owner)
	}
}

// setupPush builds the Web Push sender and gives it to owner push. A malformed
// or mismatched key pair is an error (startup stops). With no VAPID settings
// (allowed only in development and test, see config) push stays off.
func setupPush(cfg config.Config, api *posts.Handler, log *slog.Logger) (*push.Sender, error) {
	if cfg.VAPIDPrivateKey == "" {
		log.Warn("VAPID keys not set: web push is off")
		return nil, nil
	}
	sender, err := e2eNewPusher(push.Keys{Public: cfg.VAPIDPublicKey, Private: cfg.VAPIDPrivateKey}, cfg.VAPIDSubject, log)
	if err != nil {
		return nil, err // the message never contains key material
	}
	api.SetPusher(sender)
	return sender, nil
}

// setupAlertWorker starts the alert fan-out when web push is configured and the
// alerts opt-in is on. With the flag off no alert is sent, and jobs that wait
// longer than 12 hours are dropped when it is switched on later (ADR 0009).
// The radius is each device's own choice (2, 5 or 10 km, ADR 0014); config/radius.yaml is not read.
func setupAlertWorker(ctx context.Context, cfg config.Config, pool *pgxpool.Pool, sender *push.Sender, log *slog.Logger) error {
	if sender == nil || !cfg.AlertsOptIn {
		return nil
	}
	go alerts.NewWorker(pool, sender, cfg.PushTopicKey, log).Run(ctx, workerTick())
	return nil
}

// setupModeration builds the moderation worker. ANTHROPIC_API_KEY is required
// unless ENV is explicitly development or test (an unset ENV does not count),
// where a stub client that always holds is used instead. Config comes from the
// embedded config/moderation.yaml, or the file named by MODERATION_CONFIG.
func setupModeration(cfg config.Config, lookup func(string) (string, bool), pool *pgxpool.Pool, files storage.Store, log *slog.Logger) (*moderation.Worker, error) {
	mcfg, err := moderation.Default()
	if path, _ := lookup("MODERATION_CONFIG"); path != "" {
		mcfg, err = moderation.LoadFile(path)
	}
	if err != nil {
		return nil, err
	}
	key, _ := lookup("ANTHROPIC_API_KEY")
	var client moderation.Client = moderation.Stub{}
	switch {
	case key != "":
		client = moderation.NewAnthropic(key, mcfg, e2eAIBaseURL()) // "" (the real API) in every normal build
	case cfg.EnvUnset || cfg.Env == "production":
		return nil, errors.New("ANTHROPIC_API_KEY is required unless ENV=development or test is set explicitly")
	default:
		log.Warn("ANTHROPIC_API_KEY not set: moderation uses a stub that holds every post")
	}
	return moderation.NewWorker(pool, files, client, mcfg, log), nil
}

// setupAdmin builds the admin review API. ADMIN_TOKEN_HASH (hex SHA-256 of the
// admin token) is required unless ENV is explicitly development or test (an
// unset ENV does not count); without it there, the admin routes are not mounted.
// A value that is set but malformed is always an error. Never log the hash.
func setupAdmin(cfg config.Config, lookup func(string) (string, bool), pool *pgxpool.Pool, files storage.Store, log *slog.Logger) (*admin.Handler, error) {
	v, _ := lookup("ADMIN_TOKEN_HASH")
	if strings.TrimSpace(v) == "" {
		if cfg.EnvUnset || cfg.Env == "production" {
			return nil, errors.New("ADMIN_TOKEN_HASH is required unless ENV=development or test is set explicitly")
		}
		log.Warn("ADMIN_TOKEN_HASH not set: the admin API is off")
		return nil, nil
	}
	hash, err := admin.ParseTokenHash(v)
	if err != nil {
		return nil, err
	}
	if cfg.EnvUnset || cfg.Env == "production" {
		if err := admin.RejectWeakTokenHash(hash); err != nil {
			return nil, err
		}
	}
	h := admin.New(pool, files, log, hash)
	h.SetTrustedProxies(cfg.TrustedProxies)
	return h, nil
}

// setupAlerts returns the alerts subscription handler and starts the daily
// stale-subscription sweep, or returns nil when the opt-in is off (flag unset
// or no VAPID keys; a subscription could never be pushed to without them).
func setupAlerts(ctx context.Context, cfg config.Config, store push.SubStore, log *slog.Logger) *push.Alerts {
	if cfg.VAPIDPrivateKey == "" {
		if cfg.AlertsOptIn {
			log.Warn("ALERTS_OPT_IN is on but VAPID keys are not set: alerts opt-in stays off")
		}
		return nil
	}
	// Sweep whenever push is configured, so rows do not linger if the flag is turned off.
	go (&push.Sweeper{Store: store, Log: log}).Run(ctx, 24*time.Hour)
	if !cfg.AlertsOptIn {
		return nil
	}
	return push.NewAlerts(store, cfg.TrustedProxies, log)
}

// mountV1 registers the API routes, plus the VAPID key route (and the alerts
// subscription routes when alerts is non-nil) when push is configured, and the
// admin routes when adm is non-nil.
func mountV1(cfg config.Config, api *posts.Handler, alerts *push.Alerts, adm *admin.Handler, col *stats.Collector) func(*http.ServeMux) {
	return func(v1 *http.ServeMux) {
		api.Mount(v1)
		if col != nil {
			col.Mount(v1)
		}
		if adm != nil {
			adm.Mount(v1)
		}
		if cfg.VAPIDPrivateKey != "" {
			push.MountAlerts(v1, cfg.VAPIDPublicKey, alerts)
		}
	}
}

// serve runs srv (on ln if given) until it fails or ctx is done, then shuts
// down gracefully within shutdownTimeout.
func serve(ctx context.Context, srv *http.Server, ln net.Listener, shutdownTimeout time.Duration, log *slog.Logger) error {
	errc := make(chan error, 1)
	go func() {
		if ln != nil {
			errc <- srv.Serve(ln)
			return
		}
		errc <- srv.ListenAndServe()
	}()

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	log.Info("shutting down")
	sctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(sctx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
