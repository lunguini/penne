//go:build !darwin

package workspace

import "os"

func moveToTrash(path string) error { return os.RemoveAll(path) }
