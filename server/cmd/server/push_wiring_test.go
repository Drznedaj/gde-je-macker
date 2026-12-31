package main

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Drznedaj/gde-je-macker/server/internal/config"
	"github.com/Drznedaj/gde-je-macker/server/internal/httpapi"
	"github.com/Drznedaj/gde-je-macker/server/internal/posts"
	"github.com/Drznedaj/gde-je-macker/server/internal/push"
)

func TestPushWiring(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	k, err := push.GenerateKeys()
	if err != nil {
		t.Fatal(err)
	}
	other, _ := push.GenerateKeys()
	api := posts.New(nil, nil, log)

	good := config.Config{VAPIDPublicKey: k.Public, VAPIDPrivateKey: k.Private, VAPIDSubject: "https://example.org"}
	if s, err := setupPush(good, api, log); err != nil || s == nil {
		t.Fatalf("good keys: %v (sender %v)", err, s)
	}
	srv := httptest.NewServer(httpapi.NewRouter(nil, log, mountV1(good, api, nil, nil, nil)))
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/api/v1/push/vapid-key")
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		PublicKey string `json:"public_key"`
	}
	json.NewDecoder(resp.Body).Decode(&body)
	resp.Body.Close()
	if resp.StatusCode != 200 || body.PublicKey != k.Public {
		t.Errorf("vapid-key: %d %+v", resp.StatusCode, body)
	}

	// Bad pairs stop startup, and the error does not echo the keys.
	for name, c := range map[string]config.Config{
		"mismatch":    {VAPIDPublicKey: other.Public, VAPIDPrivateKey: k.Private, VAPIDSubject: "https://example.org"},
		"malformed":   {VAPIDPublicKey: "x", VAPIDPrivateKey: "y", VAPIDSubject: "https://example.org"},
		"bad subject": {VAPIDPublicKey: k.Public, VAPIDPrivateKey: k.Private, VAPIDSubject: "example.org"},
	} {
		_, err := setupPush(c, posts.New(nil, nil, log), log)
		if err == nil {
			t.Errorf("%s: want error", name)
		} else if strings.Contains(err.Error(), k.Private) {
			t.Errorf("%s: error leaks key", name)
		}
	}

	// Dev/test without VAPID: no sender, no route.
	off := config.Config{}
	if s, err := setupPush(off, api, log); err != nil || s != nil {
		t.Fatalf("off: %v (sender %v)", err, s)
	}
	srv2 := httptest.NewServer(httpapi.NewRouter(nil, log, mountV1(off, api, nil, nil, nil)))
	defer srv2.Close()
	resp, err = http.Get(srv2.URL + "/api/v1/push/vapid-key")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 404 {
		t.Errorf("unconfigured route: %d", resp.StatusCode)
	}
}
