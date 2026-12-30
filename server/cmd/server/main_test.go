package main

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"testing"
	"time"
)

func TestRequireUploads(t *testing.T) {
	if err := requireUploads("production", false); err == nil {
		t.Error("production without a usable upload dir must refuse to start")
	}
	for _, c := range []struct {
		env string
		ok  bool
	}{{"production", true}, {"development", false}, {"test", false}, {"", false}} {
		if err := requireUploads(c.env, c.ok); err != nil {
			t.Errorf("env=%q ok=%v: unexpected error %v", c.env, c.ok, err)
		}
	}
}

func TestServeGracefulShutdown(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
		w.WriteHeader(http.StatusOK)
	})
	srv := &http.Server{Handler: h, ReadHeaderTimeout: time.Second}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	go func() { done <- serve(ctx, srv, ln, 5*time.Second, log) }()

	status := make(chan int, 1)
	go func() {
		resp, err := http.Get("http://" + ln.Addr().String())
		if err != nil {
			status <- -1
			return
		}
		resp.Body.Close()
		status <- resp.StatusCode
	}()
	<-started
	cancel() // simulate SIGTERM while a request is in flight
	select {
	case <-done:
		t.Fatal("serve returned before in-flight request finished")
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	if got := <-status; got != http.StatusOK {
		t.Fatalf("in-flight request got %d", got)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serve: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("serve did not return after shutdown")
	}
}
