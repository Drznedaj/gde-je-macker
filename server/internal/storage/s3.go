package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// maxPutBytes bounds what Put buffers to compute the payload hash. Photos are
// re-encoded WebP well under 1 MB; this is a safety net, not a limit users see.
const maxPutBytes = 32 << 20

// S3 talks to an S3-compatible service with path-style URLs and SigV4.
type S3 struct {
	base      *url.URL // scheme://host[:port]
	region    string
	bucket    string
	accessKey string
	secretKey string
	client    *http.Client
	now       func() time.Time
	putTO     time.Duration // overall deadline of one Put
	otherTO   time.Duration // overall deadline of Get, Stat, Delete and List
}

// NewS3 validates c and returns the driver. No network call is made.
func NewS3(c Config) (*S3, error) {
	ep := c.Endpoint
	if !strings.Contains(ep, "://") {
		ep = "https://" + ep
	}
	u, err := url.Parse(ep)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.User != nil {
		return nil, errors.New("S3_ENDPOINT must be a host name or an http(s) URL without a path")
	}
	if c.Bucket == "" || c.Region == "" || c.AccessKey == "" || c.SecretKey == "" {
		return nil, errors.New("s3 driver needs bucket, region and keys")
	}
	return &S3{
		base:      &url.URL{Scheme: u.Scheme, Host: u.Host},
		region:    c.Region,
		bucket:    c.Bucket,
		accessKey: c.AccessKey,
		secretKey: c.SecretKey,
		client: &http.Client{
			Transport: &http.Transport{
				Proxy:                 http.ProxyFromEnvironment,
				MaxIdleConnsPerHost:   4,
				IdleConnTimeout:       60 * time.Second,
				TLSHandshakeTimeout:   10 * time.Second,
				ResponseHeaderTimeout: 20 * time.Second,
			},
			// Never follow a redirect with signed headers.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		now:     time.Now,
		putTO:   orDefault(c.PutTimeout, DefaultPutTimeout),
		otherTO: orDefault(c.OpTimeout, DefaultOpTimeout),
	}, nil
}

// newRequest builds a signed request. key == "" addresses the bucket itself.
func (s *S3) newRequest(ctx context.Context, method, key string, q url.Values, body []byte) (*http.Request, error) {
	if key != "" && !validKey(key) {
		return nil, fmt.Errorf("storage: invalid key %q", key)
	}
	p := "/" + s.bucket
	if key != "" {
		p += "/" + key
	}
	u := *s.base
	u.Path = p
	u.RawPath = uriEncode(p, true) // send exactly what is signed
	u.RawQuery = canonicalQuery(q)
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), rdr)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.ContentLength = int64(len(body))
	}
	return req, nil
}

func (s *S3) do(req *http.Request, hash string) (*http.Response, error) {
	signRequest(req, hash, s.accessKey, s.secretKey, s.region, "s3", s.now())
	return s.client.Do(req)
}

// apiError turns an error response into an error. The body (S3 error XML) holds
// no secrets; it is capped.
func apiError(op string, resp *http.Response) error {
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	return fmt.Errorf("storage: s3 %s: %s: %s", op, resp.Status, strings.TrimSpace(string(b)))
}

func (s *S3) Put(ctx context.Context, key string, r io.Reader, size int64, contentType string) error {
	if size < 0 || size > maxPutBytes {
		return fmt.Errorf("storage: object size %d out of range", size)
	}
	buf, err := io.ReadAll(io.LimitReader(r, size+1))
	if err != nil {
		return err
	}
	if int64(len(buf)) != size {
		return fmt.Errorf("storage: body is %d bytes, want %d", len(buf), size)
	}
	sum := sha256.Sum256(buf)
	hash := hex.EncodeToString(sum[:])
	ctx, cancel := context.WithTimeout(ctx, s.putTO)
	defer cancel()
	req, err := s.newRequest(ctx, http.MethodPut, key, nil, buf)
	if err != nil {
		return err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := s.do(req, hash)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return apiError("put", resp)
	}
	io.Copy(io.Discard, resp.Body)
	return nil
}

func metaFrom(resp *http.Response) Meta {
	m := Meta{Size: resp.ContentLength, ContentType: resp.Header.Get("Content-Type")}
	if t, err := http.ParseTime(resp.Header.Get("Last-Modified")); err == nil {
		m.ModTime = t
	}
	return m
}

// cancelOnClose ends the request context when the body is closed, so the
// deadline also covers streaming the body.
type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c cancelOnClose) Close() error {
	err := c.ReadCloser.Close()
	c.cancel()
	return err
}

func (s *S3) Get(ctx context.Context, key string) (io.ReadCloser, Meta, error) {
	ctx, cancel := context.WithTimeout(ctx, s.otherTO)
	req, err := s.newRequest(ctx, http.MethodGet, key, nil, nil)
	if err != nil {
		cancel()
		return nil, Meta{}, ErrNotFound
	}
	resp, err := s.do(req, emptySHA)
	if err != nil {
		cancel()
		return nil, Meta{}, err
	}
	switch resp.StatusCode {
	case http.StatusOK:
		return cancelOnClose{resp.Body, cancel}, metaFrom(resp), nil
	case http.StatusNotFound:
		resp.Body.Close()
		cancel()
		return nil, Meta{}, ErrNotFound
	}
	defer cancel()
	defer resp.Body.Close()
	return nil, Meta{}, apiError("get", resp)
}

func (s *S3) Delete(ctx context.Context, key string) error {
	ctx, cancel := context.WithTimeout(ctx, s.otherTO)
	defer cancel()
	req, err := s.newRequest(ctx, http.MethodDelete, key, nil, nil)
	if err != nil {
		return err
	}
	resp, err := s.do(req, emptySHA)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK, http.StatusNoContent, http.StatusNotFound:
		io.Copy(io.Discard, resp.Body)
		return nil
	}
	return apiError("delete", resp)
}

func (s *S3) Stat(ctx context.Context, key string) (Meta, error) {
	ctx, cancel := context.WithTimeout(ctx, s.otherTO)
	defer cancel()
	return s.stat(ctx, key)
}

// stat is Stat under the caller's deadline.
func (s *S3) stat(ctx context.Context, key string) (Meta, error) {
	req, err := s.newRequest(ctx, http.MethodHead, key, nil, nil)
	if err != nil {
		return Meta{}, ErrNotFound
	}
	resp, err := s.do(req, emptySHA)
	if err != nil {
		return Meta{}, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		return metaFrom(resp), nil
	case http.StatusNotFound:
		return Meta{}, ErrNotFound
	}
	return Meta{}, fmt.Errorf("storage: s3 head: %s", resp.Status)
}

func (s *S3) Exists(ctx context.Context, key string) (bool, error) {
	_, err := s.Stat(ctx, key)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

type listResult struct {
	IsTruncated bool   `xml:"IsTruncated"`
	NextToken   string `xml:"NextContinuationToken"`
	Contents    []struct {
		Key          string `xml:"Key"`
		Size         int64  `xml:"Size"`
		LastModified string `xml:"LastModified"`
	} `xml:"Contents"`
}

// List pages through ListObjectsV2.
func (s *S3) List(ctx context.Context) ([]Object, error) {
	var out []Object
	token := ""
	for {
		page, next, err := s.listPage(ctx, token)
		if err != nil {
			return nil, err
		}
		out = append(out, page...)
		if next == "" {
			return out, nil
		}
		token = next
	}
}

// listPage fetches one page under its own deadline. next is empty on the last page.
func (s *S3) listPage(ctx context.Context, token string) (objs []Object, next string, err error) {
	ctx, cancel := context.WithTimeout(ctx, s.otherTO)
	defer cancel()
	q := url.Values{"list-type": {"2"}}
	if token != "" {
		q.Set("continuation-token", token)
	}
	req, err := s.newRequest(ctx, http.MethodGet, "", q, nil)
	if err != nil {
		return nil, "", err
	}
	resp, err := s.do(req, emptySHA)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", apiError("list", resp)
	}
	var res listResult
	if err := xml.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(&res); err != nil {
		return nil, "", fmt.Errorf("storage: s3 list: %w", err)
	}
	for _, c := range res.Contents {
		t, _ := time.Parse(time.RFC3339, c.LastModified)
		objs = append(objs, Object{Key: c.Key, Size: c.Size, ModTime: t})
	}
	if res.IsTruncated {
		next = res.NextToken
	}
	return objs, next, nil
}
