//go:build !darwin && !linux && !windows

package workspace

func renameNoReplace(oldPath, newPath string) error { return renameChecked(oldPath, newPath) }
