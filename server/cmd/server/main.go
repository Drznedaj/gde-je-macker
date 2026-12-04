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
	"syscall"
	"time"

	"github.com/Drznedaj/gde-je-macker/server/internal/config"
	"github.com/Drznedaj/gde-je-macker/server/internal/db"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Drznedaj/gde-je-macker/server/internal/httpapi"
	"github.com/Drznedaj/gde-je-macker/server/internal/moderation"
	"github.com/Drznedaj/gde-je-macker/server/internal/posts"
	"github.com/Drznedaj/gde-je-macker/server/internal/push"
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
	api.SetChipKey(cfg.ChipHMACKey)
	api.SetTrustedProxies(cfg.TrustedProxies)
	api.SetPhotoConcurrency(cfg.PhotoConcurrency)
	api.SetMediaConcurrency(cfg.MediaMaxConcurrent)
	if err := setupPush(cfg, api, log); err != nil {
		return err
	}
	go api.RunExpiry(ctx, time.Minute)
	worker, err := setupModeration(cfg, os.LookupEnv, pool, files, log)
	if err != nil {
		return err
	}
	go worker.Run(ctx, 10*time.Second)
	alerts := setupAlerts(ctx, cfg, push.NewSubStore(pool), log)

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           httpapi.NewRouter(pool, log, mountV1(cfg, api, alerts)),
		ReadHeaderTimeout: cfg.ReadHeaderTimeout,
		ReadTimeout:       cfg.ReadTimeout,
		WriteTimeout:      cfg.WriteTimeout,
		IdleTimeout:       cfg.IdleTimeout,
	}
	log.Info("listening", "port", cfg.Port)
	return serve(ctx, srv, nil, cfg.ShutdownTimeout, log)
}

// setupPush builds the Web Push sender and gives it to owner push. A malformed
// or mismatched key pair is an error (startup stops). With no VAPID settings
// (allowed only in development and test, see config) push stays off.
func setupPush(cfg config.Config, api *posts.Handler, log *slog.Logger) error {
	if cfg.VAPIDPrivateKey == "" {
		log.Warn("VAPID keys not set: web push is off")
		return nil
	}
	sender, err := push.New(push.Keys{Public: cfg.VAPIDPublicKey, Private: cfg.VAPIDPrivateKey}, cfg.VAPIDSubject, log)
	if err != nil {
		return err // the message never contains key material
	}
	api.SetPusher(sender)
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
		client = moderation.NewAnthropic(key, mcfg, "")
	case cfg.EnvUnset || cfg.Env == "production":
		return nil, errors.New("ANTHROPIC_API_KEY is required unless ENV=development or test is set explicitly")
	default:
		log.Warn("ANTHROPIC_API_KEY not set: moderation uses a stub that holds every post")
	}
	return moderation.NewWorker(pool, files, client, mcfg, log), nil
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
// subscription routes when alerts is non-nil) when push is configured.
func mountV1(cfg config.Config, api *posts.Handler, alerts *push.Alerts) func(*http.ServeMux) {
	return func(v1 *http.ServeMux) {
		api.Mount(v1)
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
