//go:build !unix

package remote

const maxSocket = 103

// ownDir: whose a folder is, and who else may enter it, is not known here,
// so no socket is made or trusted.
func ownDir(string, bool) error { return ErrUnsupported }
