package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// Disk keeps objects as files in one directory.
type Disk struct{ dir string }

// NewDisk returns a disk driver rooted at dir (created on first Put).
func NewDisk(dir string) *Disk { return &Disk{dir: dir} }

func (d *Disk) path(key string) (string, error) {
	if !validKey(key) {
		return "", fmt.Errorf("storage: invalid key %q", key)
	}
	return filepath.Join(d.dir, key), nil
}

// Put writes through a temp file and renames, so readers never see a partial file.
func (d *Disk) Put(ctx context.Context, key string, r io.Reader, size int64, _ string) error {
	dst, err := d.path(key)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(d.dir, 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(d.dir, "upload-*.tmp")
	if err != nil {
		return err
	}
	n, werr := io.Copy(tmp, io.LimitReader(r, size+1))
	cerr := tmp.Close()
	if werr == nil && n != size {
		werr = fmt.Errorf("storage: body is %d bytes, want %d", n, size)
	}
	if err := errors.Join(werr, cerr); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), dst); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}

func (d *Disk) Get(ctx context.Context, key string) (io.ReadCloser, Meta, error) {
	p, err := d.path(key)
	if err != nil {
		return nil, Meta{}, ErrNotFound
	}
	f, err := os.Open(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, Meta{}, ErrNotFound
	}
	if err != nil {
		return nil, Meta{}, err
	}
	fi, err := f.Stat()
	if err != nil || fi.IsDir() {
		f.Close()
		return nil, Meta{}, ErrNotFound
	}
	return f, Meta{Size: fi.Size(), ContentType: "image/webp", ModTime: fi.ModTime()}, nil
}

// Open returns the file itself, which seeks.
func (d *Disk) Open(ctx context.Context, key string) (io.ReadSeekCloser, Meta, error) {
	f, meta, err := d.Get(ctx, key)
	if err != nil {
		return nil, Meta{}, err
	}
	return f.(*os.File), meta, nil
}

func (d *Disk) Delete(ctx context.Context, key string) error {
	p, err := d.path(key)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (d *Disk) Exists(ctx context.Context, key string) (bool, error) {
	_, err := d.Stat(ctx, key)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

func (d *Disk) Stat(ctx context.Context, key string) (Meta, error) {
	p, err := d.path(key)
	if err != nil {
		return Meta{}, ErrNotFound
	}
	fi, err := os.Stat(p)
	if errors.Is(err, os.ErrNotExist) || (err == nil && fi.IsDir()) {
		return Meta{}, ErrNotFound
	}
	if err != nil {
		return Meta{}, err
	}
	return Meta{Size: fi.Size(), ContentType: "image/webp", ModTime: fi.ModTime()}, nil
}

// List returns every regular file, including stale upload temp files.
func (d *Disk) List(ctx context.Context) ([]Object, error) {
	entries, err := os.ReadDir(d.dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Object
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, Object{Key: e.Name(), Size: info.Size(), ModTime: info.ModTime()})
	}
	return out, nil
}
