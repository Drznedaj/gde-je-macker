package posts

import (
	"errors"
	"fmt"
	"os"
)

// errUnsafeUploadDir means the spool directory exists but is not ours.
var errUnsafeUploadDir = errors.New("upload spool directory is not a private directory owned by this user")

func safeDir(fi os.FileInfo) bool {
	return fi.Mode()&os.ModeSymlink == 0 && fi.IsDir() && ownedByUs(fi)
}

// ensureUploadDir makes sure dir exists as a real directory (not a symlink)
// owned by this user, with mode 0700, without touching its contents. A missing
// directory is created; anything else that is not ours is refused.
func ensureUploadDir(dir string) error {
	fi, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
		fi, err = os.Lstat(dir) // re-check: another creator may have won the race
	}
	if err != nil {
		return err
	}
	if !safeDir(fi) {
		return errUnsafeUploadDir
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return fmt.Errorf("chmod upload dir: %w", err)
	}
	return nil
}

// resetUploadDir prepares the upload spool directory. Run it when the handler is
// built: files left by a crash may hold raw photos with EXIF, so they are wiped.
// A directory that already exists is used only if it is a real directory (not a
// symlink) owned by this user; otherwise nothing is touched and an error is
// returned (the temp folder is shared with other users).
func resetUploadDir(dir string) error {
	fi, err := os.Lstat(dir)
	switch {
	case err == nil:
		if !safeDir(fi) {
			return errUnsafeUploadDir
		}
		if err := os.RemoveAll(dir); err != nil {
			return err
		}
	case !errors.Is(err, os.ErrNotExist):
		return err
	}
	return ensureUploadDir(dir)
}

// privateUploadDir returns the spool directory: the fixed folder under the OS
// temp dir when it is safe, otherwise a fresh private folder (mode 0700). When
// neither works it fails closed: "" and the error (uploads are then refused).
func privateUploadDir(fixed string) (string, error) {
	err := resetUploadDir(fixed)
	if err == nil {
		return fixed, nil
	}
	dir, mkErr := os.MkdirTemp("", uploadDirName+"-*") // 0700, unique name
	if mkErr != nil {
		return "", err
	}
	return dir, err
}
