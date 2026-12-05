//go:build !unix

package posts

import "os"

// ownedByUs cannot be checked on this platform; the directory is accepted.
func ownedByUs(os.FileInfo) bool { return true }
