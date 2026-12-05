package posts

import (
	"errors"
	"fmt"
	"os"
)

// errUnsafeUploadDir means the spool directory exists but is not ours.
var errUnsafeUploadDir = errors.New("upload spool directory is not a private directory owned by this user")

// resetUploadDir prepares the upload spool directory. Run it when the handler is
// built: files left by a crash may hold raw photos with EXIF, so they are wiped.
// A directory that already exists is used only if it is a real directory (not a
// symlink) owned by this user; otherwise nothing is touched and an error is
// returned (the temp folder is shared with other users). The directory ends up
// with mode 0700.
func resetUploadDir(dir string) error {
	fi, err := os.Lstat(dir)
	switch {
	case err == nil:
		if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() || !ownedByUs(fi) {
			return errUnsafeUploadDir
		}
		if err := os.RemoveAll(dir); err != nil {
			return err
		}
	case !errors.Is(err, os.ErrNotExist):
		return err
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		return err
	}
	// Mkdir is subject to the umask and may have raced with another creator: check again.
	fi, err = os.Lstat(dir)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() || !ownedByUs(fi) {
		return errUnsafeUploadDir
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return fmt.Errorf("chmod upload dir: %w", err)
	}
	return nil
}

// privateUploadDir returns the spool directory: the fixed folder under the OS
// temp dir when it is safe, otherwise a fresh private folder (mode 0700).
func privateUploadDir(fixed string) (string, error) {
	err := resetUploadDir(fixed)
	if err == nil {
		return fixed, nil
	}
	dir, mkErr := os.MkdirTemp("", uploadDirName+"-*") // 0700, unique name
	if mkErr != nil {
		return fixed, err
	}
	return dir, err
}
