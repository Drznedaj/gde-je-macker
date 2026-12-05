//go:build unix

package posts

import (
	"os"
	"syscall"
)

// ownedByUs reports whether the file belongs to the user running the server.
func ownedByUs(fi os.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Geteuid()
}
