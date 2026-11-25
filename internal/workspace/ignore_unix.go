//go:build unix

package workspace

import "golang.org/x/sys/unix"

// A regular file can be replaced with a pipe between stat and open.
const ignoreOpenFlags = unix.O_RDONLY | unix.O_NONBLOCK | unix.O_NOCTTY
