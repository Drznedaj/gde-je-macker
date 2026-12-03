// Command server runs the Gde je Macker API.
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
	"github.com/Drznedaj/gde-je-macker/server/internal/httpapi"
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

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           httpapi.NewRouter(pool, log, mountV1(cfg, api)),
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

// mountV1 registers the API routes, plus the VAPID key route when configured.
func mountV1(cfg config.Config, api *posts.Handler) func(*http.ServeMux) {
	return func(v1 *http.ServeMux) {
		api.Mount(v1)
		if cfg.VAPIDPrivateKey != "" {
			push.MountKey(v1, cfg.VAPIDPublicKey)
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
