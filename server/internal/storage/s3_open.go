package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
)

// Open returns a seekable reader over the object. One HEAD gives the size; the
// body is fetched lazily with a Range header from the current position, so a
// range request never downloads the whole object. The S3 deadline (S3_TIMEOUT)
// covers the HEAD and every GET until Close, so a slow client cannot hold the
// connection forever.
func (s *S3) Open(ctx context.Context, key string) (io.ReadSeekCloser, Meta, error) {
	ctx, cancel := context.WithTimeout(ctx, s.otherTO)
	meta, err := s.stat(ctx, key)
	if err != nil {
		cancel()
		return nil, Meta{}, err
	}
	return &s3Reader{s: s, ctx: ctx, cancel: cancel, key: key, size: meta.Size}, meta, nil
}

type s3Reader struct {
	s      *S3
	ctx    context.Context
	cancel context.CancelFunc
	key    string
	size   int64
	pos    int64
	body   io.ReadCloser // nil until the first Read at pos
}

func (r *s3Reader) Read(p []byte) (int, error) {
	if r.pos >= r.size {
		return 0, io.EOF
	}
	if r.body == nil {
		if err := r.fetch(); err != nil {
			return 0, err
		}
	}
	n, err := r.body.Read(p)
	r.pos += int64(n)
	return n, err
}

// fetch opens the body at r.pos with a Range header.
func (r *s3Reader) fetch() error {
	req, err := r.s.newRequest(r.ctx, http.MethodGet, r.key, nil, nil)
	if err != nil {
		return ErrNotFound
	}
	if r.pos > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", r.pos))
	}
	resp, err := r.s.do(req, emptySHA)
	if err != nil {
		return err
	}
	switch resp.StatusCode {
	case http.StatusPartialContent:
	case http.StatusOK:
		// The service ignored Range: skip to the position.
		if r.pos > 0 {
			if _, err := io.CopyN(io.Discard, resp.Body, r.pos); err != nil {
				resp.Body.Close()
				return err
			}
		}
	case http.StatusNotFound:
		resp.Body.Close()
		return ErrNotFound
	default:
		defer resp.Body.Close()
		return apiError("get", resp)
	}
	r.body = resp.Body
	return nil
}

func (r *s3Reader) Seek(off int64, whence int) (int64, error) {
	var abs int64
	switch whence {
	case io.SeekStart:
		abs = off
	case io.SeekCurrent:
		abs = r.pos + off
	case io.SeekEnd:
		abs = r.size + off
	default:
		return 0, errors.New("storage: invalid seek whence")
	}
	if abs < 0 {
		return 0, errors.New("storage: negative seek position")
	}
	if abs != r.pos && r.body != nil {
		r.body.Close() // the next Read fetches from the new position
		r.body = nil
	}
	r.pos = abs
	return abs, nil
}

func (r *s3Reader) Close() error {
	var err error
	if r.body != nil {
		err = r.body.Close()
		r.body = nil
	}
	r.cancel()
	return err
}
