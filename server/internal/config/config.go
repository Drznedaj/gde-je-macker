// Package config loads server settings from the environment.
package config

import (
	"errors"
	"fmt"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config holds runtime settings. Defaults match docker-compose.yml.
type Config struct {
	DatabaseURL string
	Port        string
	PhotoDir    string
	Env         string
	// EnvUnset is true when ENV was not set and development was assumed;
	// the caller logs a warning.
	EnvUnset bool
	// PhotoConcurrency caps simultaneous photo decodes (PHOTO_CONCURRENCY).
	PhotoConcurrency int
	// MediaMaxConcurrent caps simultaneous media responses (MEDIA_MAX_CONCURRENT).
	MediaMaxConcurrent int

	// TrustedProxies lists the proxies whose X-Forwarded-For header is believed
	// (TRUSTED_PROXIES, comma-separated CIDRs or IPs). Default: loopback only.
	TrustedProxies []netip.Prefix

	// ChipHMACKey keys the microchip number hash (CHIP_HMAC_KEY, at least 32
	// bytes). Required unless ENV is explicitly development or test, which get a
	// fixed public dev key (an unset ENV does not). Never log it.
	ChipHMACKey []byte

	// VAPID keys and subject for Web Push (VAPID_PUBLIC_KEY, VAPID_PRIVATE_KEY,
	// VAPID_SUBJECT). Required unless ENV is explicitly development or test, where
	// leaving all three empty turns the push sender off. Never log the private key.
	VAPIDPublicKey  string
	VAPIDPrivateKey string
	VAPIDSubject    string

	// PushTopicKey keys the HMAC that makes the Web Push Topic header opaque
	// (PUSH_TOPIC_KEY, at least 32 bytes). Required unless ENV is explicitly
	// development or test, which get a fixed public dev key. Never log it.
	PushTopicKey []byte

	// AlertsOptIn turns on the alerts subscription endpoints and the web entry
	// point, and also gates the alert fan-out worker (ALERTS_OPT_IN, true/false).
	// Default: on only with an explicit ENV=development or test, off everywhere
	// else. Needs VAPID keys to take effect.
	AlertsOptIn bool

	ReadHeaderTimeout time.Duration
	ReadTimeout       time.Duration
	WriteTimeout      time.Duration
	IdleTimeout       time.Duration
	ShutdownTimeout   time.Duration
}

const (
	defaultDatabaseURL = "postgres://macker:macker@127.0.0.1:5432/macker?sslmode=disable"
	defaultPort        = "8080"
	defaultPhotoDir    = "./photos"

	defaultPhotoConcurrency   = 2
	defaultMediaMaxConcurrent = 32

	// MinChipKeyBytes is the shortest accepted CHIP_HMAC_KEY.
	MinChipKeyBytes = 32
	// devChipKey is public on purpose: it only exists so development works
	// without setup. Production refuses to start without a real key.
	devChipKey = "dev-only-chip-hmac-key-not-a-secret-0001"

	// MinTopicKeyBytes is the shortest accepted PUSH_TOPIC_KEY.
	MinTopicKeyBytes = 32
	devTopicKey      = "dev-only-push-topic-key-not-a-secret-0001"
)

// Load reads configuration using the given lookup function (os.LookupEnv in production).
func Load(lookup func(string) (string, bool)) (Config, error) {
	get := func(key, def string) string {
		if v, ok := lookup(key); ok && v != "" {
			return v
		}
		return def
	}
	env := strings.ToLower(strings.TrimSpace(get("ENV", "")))
	envUnset := env == ""
	if envUnset {
		env = "development"
	}
	switch env {
	case "development", "test", "production":
	default:
		return Config{}, fmt.Errorf("invalid ENV %q (want development, test or production)", env)
	}
	dbURL := get("DATABASE_URL", "")
	if dbURL == "" {
		if env == "production" {
			return Config{}, errors.New("DATABASE_URL is required when ENV=production")
		}
		dbURL = defaultDatabaseURL
	}
	c := Config{
		Env:         env,
		EnvUnset:    envUnset,
		DatabaseURL: dbURL,
		Port:        get("PORT", defaultPort),
		PhotoDir:    get("PHOTO_DIR", defaultPhotoDir),
	}
	c.PhotoConcurrency = defaultPhotoConcurrency
	if v := get("PHOTO_CONCURRENCY", ""); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 64 {
			return Config{}, fmt.Errorf("invalid PHOTO_CONCURRENCY %q", v)
		}
		c.PhotoConcurrency = n
	}
	c.MediaMaxConcurrent = defaultMediaMaxConcurrent
	if v := get("MEDIA_MAX_CONCURRENT", ""); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 1024 {
			return Config{}, fmt.Errorf("invalid MEDIA_MAX_CONCURRENT %q", v)
		}
		c.MediaMaxConcurrent = n
	}
	c.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("::1/128")}
	if v := get("TRUSTED_PROXIES", ""); v != "" {
		c.TrustedProxies = nil
		for _, part := range strings.Split(v, ",") {
			part = strings.TrimSpace(part)
			pfx, err := netip.ParsePrefix(part)
			if err != nil {
				addr, aerr := netip.ParseAddr(part)
				if aerr != nil {
					return Config{}, fmt.Errorf("invalid TRUSTED_PROXIES entry %q", part)
				}
				pfx = netip.PrefixFrom(addr, addr.BitLen())
			}
			c.TrustedProxies = append(c.TrustedProxies, pfx)
		}
	}
	// Fail closed: only an explicit ENV=development or ENV=test may use the
	// public dev key. An unset ENV (assumed development above) must not.
	explicitDev := !envUnset && (env == "development" || env == "test")
	if k := get("CHIP_HMAC_KEY", ""); k != "" {
		if len(k) < MinChipKeyBytes {
			return Config{}, fmt.Errorf("CHIP_HMAC_KEY must be at least %d bytes", MinChipKeyBytes)
		}
		if k == devChipKey && !explicitDev {
			return Config{}, errors.New("CHIP_HMAC_KEY is the public dev key; set a real secret outside ENV=development or test")
		}
		c.ChipHMACKey = []byte(k)
	} else if explicitDev {
		c.ChipHMACKey = []byte(devChipKey)
	} else {
		return Config{}, errors.New("CHIP_HMAC_KEY is required unless ENV=development or test is set explicitly")
	}
	if k := get("PUSH_TOPIC_KEY", ""); k != "" {
		if len(k) < MinTopicKeyBytes {
			return Config{}, fmt.Errorf("PUSH_TOPIC_KEY must be at least %d bytes", MinTopicKeyBytes)
		}
		if k == devTopicKey && !explicitDev {
			return Config{}, errors.New("PUSH_TOPIC_KEY is the public dev key; set a real secret outside ENV=development or test")
		}
		c.PushTopicKey = []byte(k)
	} else if explicitDev {
		c.PushTopicKey = []byte(devTopicKey)
	} else {
		return Config{}, errors.New("PUSH_TOPIC_KEY is required unless ENV=development or test is set explicitly")
	}
	c.VAPIDPublicKey = get("VAPID_PUBLIC_KEY", "")
	c.VAPIDPrivateKey = get("VAPID_PRIVATE_KEY", "")
	c.VAPIDSubject = get("VAPID_SUBJECT", "")
	nVapid := 0
	for _, v := range []string{c.VAPIDPublicKey, c.VAPIDPrivateKey, c.VAPIDSubject} {
		if v != "" {
			nVapid++
		}
	}
	if nVapid != 3 && (nVapid != 0 || !explicitDev) {
		return Config{}, errors.New("VAPID_PUBLIC_KEY, VAPID_PRIVATE_KEY and VAPID_SUBJECT are required (all three) unless ENV=development or test is set explicitly")
	}
	c.AlertsOptIn = explicitDev
	if v := get("ALERTS_OPT_IN", ""); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return Config{}, fmt.Errorf("invalid ALERTS_OPT_IN %q (want true or false)", v)
		}
		c.AlertsOptIn = b
	}
	if p, err := strconv.Atoi(c.Port); err != nil || p < 1 || p > 65535 {
		return Config{}, fmt.Errorf("invalid PORT %q", c.Port)
	}
	durs := []struct {
		key string
		def time.Duration
		dst *time.Duration
	}{
		{"READ_HEADER_TIMEOUT", 5 * time.Second, &c.ReadHeaderTimeout},
		{"READ_TIMEOUT", 15 * time.Second, &c.ReadTimeout},
		{"WRITE_TIMEOUT", 30 * time.Second, &c.WriteTimeout},
		{"IDLE_TIMEOUT", 60 * time.Second, &c.IdleTimeout},
		{"SHUTDOWN_TIMEOUT", 10 * time.Second, &c.ShutdownTimeout},
	}
	for _, d := range durs {
		v := get(d.key, "")
		if v == "" {
			*d.dst = d.def
			continue
		}
		parsed, err := time.ParseDuration(v)
		if err != nil || parsed <= 0 {
			return Config{}, fmt.Errorf("invalid %s %q", d.key, v)
		}
		*d.dst = parsed
	}
	return c, nil
}

// FromEnv loads configuration from the process environment.
func FromEnv() (Config, error) { return Load(os.LookupEnv) }
