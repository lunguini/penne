package term

import "golang.org/x/sys/unix"

// cloneFile makes dst a copy-on-write clone of src (APFS), following a
// link at src (a history kept in a dotfiles folder): dst is a file of its
// own either way.
func cloneFile(src, dst string) error { return unix.Clonefile(src, dst, 0) }
