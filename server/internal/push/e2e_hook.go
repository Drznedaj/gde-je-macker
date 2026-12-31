//go:build e2e

package push

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"time"
)

// NewForE2E is New for the browser tests (story 092, ADR 0012). The allowlist stays as in production: the test
// endpoint is https://fcm.googleapis.com/..., so registration and sending vet it as usual. Only the connection
// is different: every push request goes to the fake push receiver at addr (plain HTTP, no TLS).
// This file exists only with the build tag "e2e"; the normal server binary has no way to reach it.
func NewForE2E(keys Keys, subject string, log *slog.Logger, addr string) (*Sender, error) {
	d := &net.Dialer{Timeout: requestTimeout}
	c := &http.Client{Transport: &http.Transport{
		DialContext:     func(ctx context.Context, network, _ string) (net.Conn, error) { return d.DialContext(ctx, network, addr) },
		DialTLSContext:  func(ctx context.Context, network, _ string) (net.Conn, error) { return d.DialContext(ctx, network, addr) },
		IdleConnTimeout: 5 * time.Second,
	}}
	s, err := newSender(keys, subject, log, c)
	if err != nil {
		return nil, err
	}
	s.allow = AllowedEndpoint
	return s, nil
}
