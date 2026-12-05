package config

import (
	"strings"
	"testing"
	"time"
)

// rawEnv serves m, plus a valid PUSH_TOPIC_KEY unless m sets one (use "" to
// leave it unset; TestTopicKey covers those rules).
func rawEnv(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) {
		if k == "PUSH_TOPIC_KEY" {
			if v, ok := m[k]; ok {
				return v, true
			}
			return strings.Repeat("t", MinTopicKeyBytes), true
		}
		v, ok := m[k]
		return v, ok
	}
}

func TestTopicKey(t *testing.T) {
	key := strings.Repeat("t", MinTopicKeyBytes)
	for _, e := range []string{"development", "test"} {
		c, err := Load(rawEnv(map[string]string{"ENV": e, "PUSH_TOPIC_KEY": ""}))
		if err != nil || string(c.PushTopicKey) != devTopicKey || len(c.PushTopicKey) < MinTopicKeyBytes {
			t.Fatalf("ENV=%s must get the dev topic key: %v", e, err)
		}
	}
	prod := map[string]string{"ENV": "production", "DATABASE_URL": "postgres://x", "CHIP_HMAC_KEY": strings.Repeat("k", MinChipKeyBytes),
		"VAPID_PUBLIC_KEY": "p", "VAPID_PRIVATE_KEY": "k", "VAPID_SUBJECT": "https://x.rs", "PUSH_TOPIC_KEY": ""}
	if _, err := Load(rawEnv(prod)); err == nil {
		t.Fatal("production without PUSH_TOPIC_KEY must fail")
	}
	prod["PUSH_TOPIC_KEY"] = devTopicKey
	if _, err := Load(rawEnv(prod)); err == nil {
		t.Fatal("production must refuse the dev topic key")
	}
	prod["PUSH_TOPIC_KEY"] = key[:MinTopicKeyBytes-1]
	if _, err := Load(rawEnv(prod)); err == nil {
		t.Fatal("a short topic key must fail")
	}
	prod["PUSH_TOPIC_KEY"] = key
	if c, err := Load(rawEnv(prod)); err != nil || string(c.PushTopicKey) != key {
		t.Fatalf("valid topic key rejected: %v", err)
	}
	if _, err := Load(rawEnv(map[string]string{"ENV": "development", "PUSH_TOPIC_KEY": "short"})); err == nil {
		t.Fatal("a short topic key must fail in development too")
	}
	// An unset ENV (assumed development) does not get the dev key.
	if _, err := Load(rawEnv(map[string]string{"CHIP_HMAC_KEY": strings.Repeat("k", MinChipKeyBytes),
		"VAPID_PUBLIC_KEY": "p", "VAPID_PRIVATE_KEY": "k", "VAPID_SUBJECT": "https://x.rs", "PUSH_TOPIC_KEY": ""})); err == nil {
		t.Fatal("unset ENV without PUSH_TOPIC_KEY must fail")
	}
}

// env adds a valid CHIP_HMAC_KEY unless the test sets one, so tests about other
// settings do not depend on the chip key rules (see TestChipKey for those).
func env(m map[string]string) func(string) (string, bool) {
	out := map[string]string{"CHIP_HMAC_KEY": strings.Repeat("k", MinChipKeyBytes),
		"VAPID_PUBLIC_KEY": "pub", "VAPID_PRIVATE_KEY": "priv", "VAPID_SUBJECT": "https://example.org"}
	for k, v := range m {
		out[k] = v
	}
	return rawEnv(out)
}

func TestDefaults(t *testing.T) {
	c, err := Load(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if c.Port != "8080" || c.DatabaseURL != defaultDatabaseURL || c.PhotoDir != "./photos" {
		t.Fatalf("unexpected defaults: %+v", c)
	}
}

func TestOverrides(t *testing.T) {
	c, err := Load(env(map[string]string{"PORT": "9000", "DATABASE_URL": "postgres://x", "PHOTO_DIR": "/data"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.Port != "9000" || c.DatabaseURL != "postgres://x" || c.PhotoDir != "/data" {
		t.Fatalf("unexpected: %+v", c)
	}
}

func TestInvalidPort(t *testing.T) {
	for _, p := range []string{"abc", "0", "70000"} {
		if _, err := Load(env(map[string]string{"PORT": p})); err == nil {
			t.Fatalf("expected error for PORT=%q", p)
		}
	}
}

func TestProductionRequiresDatabaseURL(t *testing.T) {
	if _, err := Load(env(map[string]string{"ENV": "production"})); err == nil {
		t.Fatal("expected error when DATABASE_URL missing in production")
	}
	if _, err := Load(env(map[string]string{"ENV": "production", "DATABASE_URL": ""})); err == nil {
		t.Fatal("expected error when DATABASE_URL empty in production")
	}
	c, err := Load(env(map[string]string{"ENV": "production", "DATABASE_URL": "postgres://x", "CHIP_HMAC_KEY": strings.Repeat("k", MinChipKeyBytes)}))
	if err != nil || c.DatabaseURL != "postgres://x" {
		t.Fatalf("unexpected: %+v %v", c, err)
	}
	if _, err := Load(env(map[string]string{"ENV": "development"})); err != nil {
		t.Fatalf("dev default should apply: %v", err)
	}
}

func TestEnvValidation(t *testing.T) {
	for _, v := range []string{"development", "test", "Production", "TEST"} {
		c, err := Load(env(map[string]string{"ENV": v, "DATABASE_URL": "postgres://x", "CHIP_HMAC_KEY": strings.Repeat("k", MinChipKeyBytes)}))
		if err != nil || c.EnvUnset || c.Env != strings.ToLower(v) {
			t.Fatalf("ENV=%q: %+v %v", v, c, err)
		}
	}
	for _, v := range []string{"prod", "staging", "dev"} {
		if _, err := Load(env(map[string]string{"ENV": v})); err == nil {
			t.Fatalf("expected error for ENV=%q", v)
		}
	}
	c, err := Load(env(nil))
	if err != nil || c.Env != "development" || !c.EnvUnset {
		t.Fatalf("unset ENV: %+v %v", c, err)
	}
}

func TestPhotoConcurrency(t *testing.T) {
	c, err := Load(env(nil))
	if err != nil || c.PhotoConcurrency != 2 {
		t.Fatalf("default: %+v %v", c, err)
	}
	c, err = Load(env(map[string]string{"PHOTO_CONCURRENCY": "4"}))
	if err != nil || c.PhotoConcurrency != 4 {
		t.Fatalf("override: %+v %v", c, err)
	}
	for _, v := range []string{"0", "x", "-1", "1000"} {
		if _, err := Load(env(map[string]string{"PHOTO_CONCURRENCY": v})); err == nil {
			t.Fatalf("expected error for %q", v)
		}
	}
}

func TestMediaMaxConcurrent(t *testing.T) {
	c, err := Load(env(nil))
	if err != nil || c.MediaMaxConcurrent != 32 {
		t.Fatalf("default: %+v %v", c, err)
	}
	c, err = Load(env(map[string]string{"MEDIA_MAX_CONCURRENT": "7"}))
	if err != nil || c.MediaMaxConcurrent != 7 {
		t.Fatalf("override: %+v %v", c, err)
	}
	for _, v := range []string{"0", "x", "-1", "1025"} {
		if _, err := Load(env(map[string]string{"MEDIA_MAX_CONCURRENT": v})); err == nil {
			t.Fatalf("expected error for %q", v)
		}
	}
}

func TestTimeouts(t *testing.T) {
	c, err := Load(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if c.ReadHeaderTimeout != 5*time.Second || c.ReadTimeout <= 0 || c.WriteTimeout <= 0 || c.IdleTimeout <= 0 || c.ShutdownTimeout <= 0 {
		t.Fatalf("bad default timeouts: %+v", c)
	}
	c, err = Load(env(map[string]string{"WRITE_TIMEOUT": "45s"}))
	if err != nil || c.WriteTimeout != 45*time.Second {
		t.Fatalf("override failed: %+v %v", c, err)
	}
	for _, v := range []string{"abc", "0", "-1s"} {
		if _, err := Load(env(map[string]string{"READ_TIMEOUT": v})); err == nil {
			t.Fatalf("expected error for %q", v)
		}
	}
}

func TestChipKey(t *testing.T) {
	key := strings.Repeat("k", MinChipKeyBytes)
	// Explicit development and test get the fixed dev key.
	for _, e := range []string{"development", "test"} {
		c, err := Load(rawEnv(map[string]string{"ENV": e}))
		if err != nil || string(c.ChipHMACKey) != devChipKey || len(c.ChipHMACKey) < MinChipKeyBytes {
			t.Fatalf("ENV=%s must get the dev key: %v", e, err)
		}
	}
	// Fail closed: an unset ENV (assumed development) does not.
	if _, err := Load(rawEnv(nil)); err == nil {
		t.Fatal("unset ENV without CHIP_HMAC_KEY must fail")
	}
	if _, err := Load(rawEnv(map[string]string{"CHIP_HMAC_KEY": devChipKey})); err == nil {
		t.Fatal("unset ENV must refuse the dev key")
	}
	if c, err := Load(rawEnv(map[string]string{"CHIP_HMAC_KEY": key, "VAPID_PUBLIC_KEY": "p", "VAPID_PRIVATE_KEY": "k", "VAPID_SUBJECT": "https://x.rs"})); err != nil || string(c.ChipHMACKey) != key {
		t.Fatalf("unset ENV with a real key must work: %v", err)
	}
	prod := map[string]string{"ENV": "production", "DATABASE_URL": "postgres://x"}
	if _, err := Load(rawEnv(prod)); err == nil {
		t.Fatal("production without CHIP_HMAC_KEY must fail")
	}
	prod["CHIP_HMAC_KEY"] = devChipKey
	if _, err := Load(rawEnv(prod)); err == nil {
		t.Fatal("production must refuse the dev key")
	}
	prod["CHIP_HMAC_KEY"] = key[:MinChipKeyBytes-1]
	if _, err := Load(rawEnv(prod)); err == nil {
		t.Fatal("a short key must fail")
	}
	prod["CHIP_HMAC_KEY"] = key
	prod["VAPID_PUBLIC_KEY"], prod["VAPID_PRIVATE_KEY"], prod["VAPID_SUBJECT"] = "p", "k", "https://x.rs"
	if c, err := Load(rawEnv(prod)); err != nil || string(c.ChipHMACKey) != key {
		t.Fatalf("valid key rejected: %v", err)
	}
	if _, err := Load(rawEnv(map[string]string{"ENV": "development", "CHIP_HMAC_KEY": "short"})); err == nil {
		t.Fatal("a short key must fail in development too")
	}
}

func TestVAPIDKeys(t *testing.T) {
	chip := map[string]string{"CHIP_HMAC_KEY": strings.Repeat("k", MinChipKeyBytes)}
	with := func(extra map[string]string) func(string) (string, bool) {
		m := map[string]string{}
		for k, v := range chip {
			m[k] = v
		}
		for k, v := range extra {
			m[k] = v
		}
		return rawEnv(m)
	}
	// Explicit dev and test may leave all three empty (sender off).
	for _, e := range []string{"development", "test"} {
		c, err := Load(with(map[string]string{"ENV": e}))
		if err != nil || c.VAPIDPublicKey != "" {
			t.Fatalf("ENV=%s without VAPID: %+v %v", e, c, err)
		}
	}
	// Production, an unset ENV and a partial set must fail.
	if _, err := Load(with(map[string]string{"ENV": "production", "DATABASE_URL": "postgres://x"})); err == nil {
		t.Fatal("production without VAPID must fail")
	}
	if _, err := Load(with(nil)); err == nil {
		t.Fatal("unset ENV without VAPID must fail")
	}
	if _, err := Load(with(map[string]string{"ENV": "test", "VAPID_PUBLIC_KEY": "p"})); err == nil {
		t.Fatal("partial VAPID config must fail")
	}
	c, err := Load(with(map[string]string{"ENV": "production", "DATABASE_URL": "postgres://x",
		"VAPID_PUBLIC_KEY": "p", "VAPID_PRIVATE_KEY": "k", "VAPID_SUBJECT": "mailto:a@b.rs"}))
	if err != nil || c.VAPIDSubject != "mailto:a@b.rs" {
		t.Fatalf("full VAPID config: %+v %v", c, err)
	}
}

func TestAlertsOptIn(t *testing.T) {
	for _, tc := range []struct {
		env, flag string
		want      bool
	}{
		{"development", "", true}, {"test", "", true}, {"", "", false},
		{"production", "", false}, {"production", "true", true}, {"development", "false", false}, {"test", "0", false},
	} {
		m := map[string]string{"ENV": tc.env, "DATABASE_URL": "postgres://x", "ALERTS_OPT_IN": tc.flag}
		c, err := Load(env(m))
		if err != nil || c.AlertsOptIn != tc.want {
			t.Errorf("ENV=%q flag=%q: got %v err=%v want %v", tc.env, tc.flag, c.AlertsOptIn, err, tc.want)
		}
	}
	if _, err := Load(env(map[string]string{"ENV": "test", "ALERTS_OPT_IN": "maybe"})); err == nil {
		t.Error("bad ALERTS_OPT_IN accepted")
	}
}
