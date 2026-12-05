// Package storage keeps photo files behind one small interface with two
// drivers: local disk (default, development) and S3-compatible object storage
// (Hetzner Object Storage, Cloudflare R2). The driver is chosen by environment
// variables only. Visitors never talk to the bucket; the server streams.
package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"
)

// ErrNotFound is returned when a key does not exist.
var ErrNotFound = errors.New("storage: not found")

// Meta describes a stored object.
type Meta struct {
	Size        int64
	ContentType string
	ModTime     time.Time
}

// Object is one entry of a listing.
type Object struct {
	Key     string
	Size    int64
	ModTime time.Time
}

// Store is a flat key -> bytes store. Keys are single path segments
// (for example "<uuid>.webp"); anything else is rejected.
type Store interface {
	// Put stores exactly size bytes from r under key, replacing any object.
	Put(ctx context.Context, key string, r io.Reader, size int64, contentType string) error
	// Get opens the object for streaming. The caller closes the reader.
	Get(ctx context.Context, key string) (io.ReadCloser, Meta, error)
	// Open is Get for serving: the reader seeks, so http.ServeContent can answer
	// Range requests without reading the whole object. Disk returns the *os.File;
	// S3 opens one ranged GET per read position, all under one deadline that ends
	// at Close. The caller closes the reader.
	Open(ctx context.Context, key string) (io.ReadSeekCloser, Meta, error)
	// Delete removes the object. A missing key is not an error.
	Delete(ctx context.Context, key string) error
	// Exists reports whether the key is present.
	Exists(ctx context.Context, key string) (bool, error)
	// Stat returns the metadata without the body (ErrNotFound if missing).
	Stat(ctx context.Context, key string) (Meta, error)
	// List returns every object (used by the orphan sweep).
	List(ctx context.Context) ([]Object, error)
}

// Config selects and configures the driver.
type Config struct {
	Driver    string // "disk" (default) or "s3"
	Dir       string // disk driver directory
	Endpoint  string
	Region    string
	Bucket    string
	AccessKey string
	SecretKey string
	// Overall per-request deadlines of the s3 driver; zero means the default.
	PutTimeout time.Duration // S3_PUT_TIMEOUT, default 30s
	OpTimeout  time.Duration // S3_TIMEOUT (Get, Stat, Delete, each List page), default 10s
}

// Default S3 deadlines, on top of the transport timeouts.
const (
	DefaultPutTimeout = 30 * time.Second
	DefaultOpTimeout  = 10 * time.Second
)

func orDefault(d, def time.Duration) time.Duration {
	if d <= 0 {
		return def
	}
	return d
}

// IsTimeout reports whether err came from a deadline or a network timeout, so
// callers can answer 503 (try again later) instead of 500.
func IsTimeout(err error) bool {
	var ne net.Error
	return errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout())
}

func parseTimeout(name, v string) (time.Duration, error) {
	if v == "" {
		return 0, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("invalid %s %q (want a positive duration such as 30s)", name, v)
	}
	return d, nil
}

// LoadConfig reads PHOTO_STORAGE and the S3_* variables. photoDir is the disk
// driver's directory. With PHOTO_STORAGE=s3 every S3 value is required.
// Secrets are never part of an error message.
func LoadConfig(lookup func(string) (string, bool), photoDir string) (Config, error) {
	get := func(k string) string {
		v, _ := lookup(k)
		return strings.TrimSpace(v)
	}
	c := Config{Driver: strings.ToLower(get("PHOTO_STORAGE")), Dir: photoDir}
	switch c.Driver {
	case "", "disk":
		c.Driver = "disk"
		return c, nil
	case "s3":
	default:
		return Config{}, fmt.Errorf("invalid PHOTO_STORAGE %q (want disk or s3)", c.Driver)
	}
	c.Endpoint, c.Region, c.Bucket = get("S3_ENDPOINT"), get("S3_REGION"), get("S3_BUCKET")
	c.AccessKey, c.SecretKey = get("S3_ACCESS_KEY"), get("S3_SECRET_KEY")
	var err error
	if c.PutTimeout, err = parseTimeout("S3_PUT_TIMEOUT", get("S3_PUT_TIMEOUT")); err != nil {
		return Config{}, err
	}
	if c.OpTimeout, err = parseTimeout("S3_TIMEOUT", get("S3_TIMEOUT")); err != nil {
		return Config{}, err
	}
	var missing []string
	for _, f := range []struct{ name, val string }{
		{"S3_ENDPOINT", c.Endpoint}, {"S3_REGION", c.Region}, {"S3_BUCKET", c.Bucket},
		{"S3_ACCESS_KEY", c.AccessKey}, {"S3_SECRET_KEY", c.SecretKey},
	} {
		if f.val == "" {
			missing = append(missing, f.name)
		}
	}
	if len(missing) > 0 {
		return Config{}, fmt.Errorf("PHOTO_STORAGE=s3 needs %s", strings.Join(missing, ", "))
	}
	// Photos and signed requests must not travel in plaintext: plain http is accepted only when
	// ENV is explicitly development or test (local MinIO). An unset or any other ENV refuses it.
	if env := strings.ToLower(get("ENV")); env != "development" && env != "test" &&
		strings.HasPrefix(strings.ToLower(c.Endpoint), "http://") {
		return Config{}, errors.New("S3_ENDPOINT must be an https:// URL (plain http is allowed only with ENV=development or ENV=test)")
	}
	return c, nil
}

// New builds the driver chosen by c.
func New(c Config) (Store, error) {
	if c.Driver == "s3" {
		return NewS3(c)
	}
	return NewDisk(c.Dir), nil
}

// validKey allows one plain file name: no separators, no dot segments.
func validKey(k string) bool {
	return k != "" && k != "." && k != ".." && !strings.ContainsAny(k, "/\\\x00") && len(k) <= 200
}
