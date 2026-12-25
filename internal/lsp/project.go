package lsp

import (
	"os"
	"path/filepath"
	"runtime"

	"github.com/lunguini/penne/internal/lang"
)

// What a project says of a server beside its languages' own: whether it is
// one that uses it, and the server it has among its packages. Both read the
// disk: not for the loop.

// Uses reports whether the project at root has what w asks for, for a file
// in dir: a file named so in dir or a folder above it, and one of the
// packages installed where that file would import it from.
func Uses(w lang.When, dir, root string) bool {
	if len(w.Packages) > 0 {
		found := false
		for _, name := range w.Packages {
			if _, found = ProjectPackage(dir, root, name); found {
				break
			}
		}
		if !found {
			return false
		}
	}
	return len(w.Files) == 0 || upward(dir, root, func(dir string) bool {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			for _, g := range w.Files {
				if !e.IsDir() && g.Match(e.Name()) {
					return true
				}
			}
		}
		return false
	})
}

// ProjectProgram is the program called command among the packages of the
// project at root, for a file in dir ("": none).
func ProjectProgram(dir, root, command string) (path string) {
	if filepath.Base(command) != command {
		return ""
	}
	if runtime.GOOS == "windows" {
		command += ".cmd"
	}
	upward(dir, root, func(dir string) bool {
		at := filepath.Join(dir, "node_modules", ".bin", command)
		if isExecutable(at) {
			path = at
		}
		return path != ""
	})
	return path
}

// upward calls look with dir and each folder above it, up to and with root,
// until it finds what it looks for.
func upward(dir, root string, look func(dir string) bool) bool {
	for {
		if look(dir) {
			return true
		}
		up := filepath.Dir(dir)
		if dir == root || up == dir {
			return false
		}
		dir = up
	}
}
